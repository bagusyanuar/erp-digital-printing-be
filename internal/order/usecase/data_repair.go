package usecase

// Temporary data-repair flow: re-enter transactions that were recorded outside
// the app while the server was down (14-17 Dec 2026), through the normal
// ticket -> cashier -> invoice flow but with the real (backdated) times.
// Remove this file, the handler helpers and the "Repair" usecase methods once
// all data has been entered.

import (
	"context"
	"fmt"
	"strings"
	"time"

	orderDomain "github.com/bagusyanuar/erp-digital-printing-be/internal/order/domain"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

// WIB is fixed at UTC+7 (no DST), so a fixed zone avoids depending on tzdata.
var wib = time.FixedZone("WIB", 7*60*60)

// Backdated tickets are only accepted inside the outage window:
// 14 Dec 2026 00:00 WIB (inclusive) to 18 Dec 2026 00:00 WIB (exclusive).
// Payments of those tickets may be dated up to now.
var (
	DataRepairWindowStart = time.Date(2026, 12, 14, 0, 0, 0, 0, wib)
	DataRepairWindowEnd   = time.Date(2026, 12, 18, 0, 0, 0, 0, wib)
)

// payDateTolerance absorbs small clock differences between browser and server.
const payDateTolerance = 5 * time.Minute

func isRepairOrder(order *orderDomain.Order) bool {
	return strings.HasPrefix(order.JobNumber, orderDomain.JobPrefixRepair+"/")
}

// checkRepairPayment keeps the two flows apart: JOB-R orders are only paid
// through the data-repair flow (with a date), other orders only normally.
func checkRepairPayment(order *orderDomain.Order, backdate *time.Time) error {
	if backdate == nil {
		if isRepairOrder(order) {
			return orderDomain.ErrRepairOrderNeedsRepairFlow
		}
		return nil
	}
	if !isRepairOrder(order) {
		return orderDomain.ErrNotRepairOrder
	}
	notBefore := order.CreatedAt
	if order.InvoicedAt != nil && order.InvoicedAt.After(notBefore) {
		notBefore = *order.InvoicedAt
	}
	if backdate.Before(notBefore) || backdate.After(time.Now().Add(payDateTolerance)) {
		return fmt.Errorf("%w: %s (allowed %s to now)", orderDomain.ErrDataRepairInvalidPayDate,
			backdate.In(wib).Format("2006-01-02 15:04"), notBefore.In(wib).Format("2006-01-02 15:04"))
	}
	return nil
}

func checkTicketDate(transactionDate time.Time) error {
	if transactionDate.Before(DataRepairWindowStart) || !transactionDate.Before(DataRepairWindowEnd) {
		return fmt.Errorf("%w: %s (allowed %s to %s)", orderDomain.ErrDataRepairOutsideWindow,
			transactionDate.In(wib).Format("2006-01-02 15:04"),
			DataRepairWindowStart.Format("2006-01-02 15:04"),
			DataRepairWindowEnd.Add(-time.Minute).Format("2006-01-02 15:04"))
	}
	return nil
}

// CreateRepairTicket creates a backdated JOB-R ticket (DRAFT or
// PENDING_PAYMENT), the data-repair counterpart of SaveDraft/SubmitToCashier.
func (u *orderUsecase) CreateRepairTicket(ctx context.Context, order *orderDomain.Order, status string, transactionDate time.Time) error {
	if status != orderDomain.StatusDraft && status != orderDomain.StatusPendingPayment {
		return fmt.Errorf("invalid status for data-repair ticket: %s", status)
	}
	if err := checkTicketDate(transactionDate); err != nil {
		return err
	}
	backdate := transactionDate.In(wib)
	if err := u.createOrder(ctx, order, status, &backdate); err != nil {
		return err
	}
	u.logger.Info("data-repair: ticket created",
		zap.String("order_id", order.ID.String()),
		zap.String("job_number", order.JobNumber),
		zap.Time("transaction_date", backdate))
	return nil
}

// ProcessPaymentRepair pays a JOB-R ticket with the real payment time.
func (u *orderUsecase) ProcessPaymentRepair(
	ctx context.Context,
	orderID uuid.UUID,
	cashierID uuid.UUID,
	resellerID *uuid.UUID,
	customerName string,
	customerPhone string,
	payments []orderDomain.PaymentItem,
	itemPrices []orderDomain.OrderItemPrice,
	paymentDate time.Time,
) (*orderDomain.Order, error) {
	backdate := paymentDate.In(wib)
	return u.processPayment(ctx, orderID, cashierID, resellerID, customerName, customerPhone, payments, itemPrices, &backdate)
}

// RepayRepair records a repayment of a JOB-R order with the real payment time.
func (u *orderUsecase) RepayRepair(
	ctx context.Context,
	orderID uuid.UUID,
	cashierID uuid.UUID,
	payments []orderDomain.PaymentItem,
	paymentDate time.Time,
) (*orderDomain.Order, error) {
	order, err := u.orderRepo.FindByID(ctx, orderID)
	if err != nil {
		return nil, fmt.Errorf("order not found: %w", err)
	}
	backdate := paymentDate.In(wib)
	if err := checkRepairPayment(order, &backdate); err != nil {
		return nil, err
	}
	return u.repay(ctx, orderID, cashierID, payments, &backdate)
}

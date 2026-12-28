package usecase

// Temporary data-repair flow: re-enter transactions that were recorded outside
// the app while the server was down (14-17 Dec 2026). Remove this file, the
// handler and the route once all data has been entered.

import (
	"context"
	"errors"
	"fmt"
	"time"

	orderDomain "github.com/bagusyanuar/erp-digital-printing-be/internal/order/domain"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

// WIB is fixed at UTC+7 (no DST), so a fixed zone avoids depending on tzdata.
var wib = time.FixedZone("WIB", 7*60*60)

// Backdated transactions are only accepted inside the outage window:
// 14 Dec 2026 00:00 WIB (inclusive) to 18 Dec 2026 00:00 WIB (exclusive).
var (
	DataRepairWindowStart = time.Date(2026, 12, 14, 0, 0, 0, 0, wib)
	DataRepairWindowEnd   = time.Date(2026, 12, 18, 0, 0, 0, 0, wib)
)

func (u *orderUsecase) CreateDataRepairOrder(
	ctx context.Context,
	order *orderDomain.Order,
	userID uuid.UUID,
	transactionDate time.Time,
	customerName string,
	customerPhone string,
	payments []orderDomain.PaymentItem,
) (*orderDomain.Order, error) {
	if transactionDate.Before(DataRepairWindowStart) || !transactionDate.Before(DataRepairWindowEnd) {
		return nil, fmt.Errorf("%w: %s (allowed %s to %s)", orderDomain.ErrDataRepairOutsideWindow,
			transactionDate.In(wib).Format("2006-01-02 15:04"),
			DataRepairWindowStart.Format("2006-01-02 15:04"),
			DataRepairWindowEnd.Add(-time.Minute).Format("2006-01-02 15:04"))
	}
	if len(payments) == 0 {
		return nil, errors.New("at least one payment is required")
	}

	backdate := transactionDate.In(wib)

	// The data-repair account is recorded as designer and cashier, so these
	// orders never show up as a real designer's work.
	order.DesignerID = userID
	order.CustomerName = &customerName
	order.CustomerPhone = &customerPhone

	if err := u.createOrder(ctx, order, orderDomain.StatusPendingPayment, &backdate); err != nil {
		return nil, err
	}

	paid, err := u.processPayment(ctx, order.ID, userID, order.ResellerID, customerName, customerPhone, payments, nil, &backdate)
	if err != nil {
		// Do not leave a half-entered order waiting in the cashier queue.
		if delErr := u.db.WithContext(ctx).Delete(&orderDomain.Order{}, "id = ?", order.ID).Error; delErr != nil {
			u.logger.Error("data-repair: failed to remove unpaid order after payment error",
				zap.String("order_id", order.ID.String()), zap.Error(delErr))
		}
		return nil, err
	}

	u.logger.Info("data-repair: order entered",
		zap.String("order_id", paid.ID.String()),
		zap.String("job_number", paid.JobNumber),
		zap.String("user_id", userID.String()),
		zap.Time("transaction_date", backdate))

	return paid, nil
}

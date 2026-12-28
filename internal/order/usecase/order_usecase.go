package usecase

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	cashFlowDomain "github.com/bagusyanuar/erp-digital-printing-be/internal/cashflow/domain"
	orderDomain "github.com/bagusyanuar/erp-digital-printing-be/internal/order/domain"
	productDomain "github.com/bagusyanuar/erp-digital-printing-be/internal/product/domain"
	resellerDomain "github.com/bagusyanuar/erp-digital-printing-be/internal/reseller/domain"
	"github.com/bagusyanuar/erp-digital-printing-be/pkg/request"
	"github.com/google/uuid"
	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func roundMoney(val float64) float64 {
	return math.Round(val*100) / 100
}

func roundQty(val float64) float64 {
	return math.Round(val*10000) / 10000
}

// lockedOrderState is the subset of an order row re-read under a row lock
// inside a payment transaction.
type lockedOrderState struct {
	Status     string
	GrandTotal float64
	AmountPaid float64
}

// lockOrderForPayment locks the order row (SELECT ... FOR UPDATE) within tx and
// returns its current state. Payment flows must validate against this state,
// not against a copy read before the transaction: otherwise concurrent
// requests (double-click, client retry while the server is slow) all pass the
// check and each records a payment.
func lockOrderForPayment(ctx context.Context, tx *gorm.DB, orderID uuid.UUID) (*lockedOrderState, error) {
	var state lockedOrderState
	err := tx.WithContext(ctx).
		Model(&orderDomain.Order{}).
		Clauses(clause.Locking{Strength: "UPDATE"}).
		Select("status", "grand_total", "amount_paid").
		Where("id = ?", orderID).
		Take(&state).Error
	if err != nil {
		return nil, fmt.Errorf("failed to lock order: %w", err)
	}
	return &state, nil
}

type orderUsecase struct {
	orderRepo    orderDomain.OrderRepository
	productRepo  productDomain.ProductRepository
	resellerRepo resellerDomain.ResellerRepository
	cashFlowRepo cashFlowDomain.CashFlowRepository
	db           *gorm.DB
	logger       *zap.Logger
}

func NewOrderUsecase(
	orderRepo orderDomain.OrderRepository,
	productRepo productDomain.ProductRepository,
	resellerRepo resellerDomain.ResellerRepository,
	cashFlowRepo cashFlowDomain.CashFlowRepository,
	db *gorm.DB,
	logger *zap.Logger,
) orderDomain.OrderUsecase {
	return &orderUsecase{
		orderRepo:    orderRepo,
		productRepo:  productRepo,
		resellerRepo: resellerRepo,
		cashFlowRepo: cashFlowRepo,
		db:           db,
		logger:       logger,
	}
}


func (u *orderUsecase) validateUOMAndGetQty(item *orderDomain.OrderItem) (float64, error) {
	if item.Quantity <= 0 {
		return 0, errors.New("quantity must be greater than 0")
	}
	switch item.UOM {
	case productDomain.UomM2:
		if item.LengthM == nil || *item.LengthM <= 0 {
			return 0, errors.New("length_m is required and must be greater than 0 for UOM m2")
		}
		if item.WidthM == nil || *item.WidthM <= 0 {
			return 0, errors.New("width_m is required and must be greater than 0 for UOM m2")
		}
		areaM2 := *item.LengthM * *item.WidthM * float64(item.Quantity)
		return roundQty(areaM2), nil

	case productDomain.UomMLari:
		if item.LengthM == nil || *item.LengthM <= 0 {
			return 0, errors.New("length_m is required and must be greater than 0 for UOM m_lari")
		}
		lengthM := *item.LengthM * float64(item.Quantity)
		return roundQty(lengthM), nil

	case productDomain.UomBox, productDomain.UomPcs:
		item.LengthM = nil
		item.WidthM = nil
		return float64(item.Quantity), nil

	default:
		return 0, fmt.Errorf("invalid UOM: %s", item.UOM)
	}
}

// createOrder is the shared internal logic for creating an order. backdate is
// nil for normal orders; for data-repair orders it is the real transaction
// time, used for created_at and a JOB-R number of that day.
func (u *orderUsecase) createOrder(ctx context.Context, order *orderDomain.Order, status string, backdate *time.Time) error {
	order.Status = status
	order.PaymentStatus = orderDomain.PaymentStatusUnpaid
	order.InvoiceNumber = nil

	// Validate items
	if len(order.OrderItems) == 0 {
		return errors.New("order must have at least one item")
	}

	// Determine Customer Level
	var customerLevelID uuid.UUID
	if order.ResellerID != nil && *order.ResellerID != uuid.Nil {
		reseller, err := u.resellerRepo.FindByID(ctx, *order.ResellerID)
		if err != nil {
			return fmt.Errorf("failed to find reseller: %w", err)
		}
		if reseller.CustomerLevelID != nil {
			customerLevelID = *reseller.CustomerLevelID
		} else {
			// Fallback default reseller level UUID
			customerLevelID = uuid.MustParse("d2c67ef8-82e4-4d8b-968b-5a1e2f5b6154")
		}
	} else {
		// Default End User level UUID
		customerLevelID = uuid.MustParse("b3c8f3a3-b26a-4638-b7f2-841a54774844")
	}

	var totalProductPrice float64
	var totalAdditionalCost float64

	for i := range order.OrderItems {
		item := &order.OrderItems[i]

		calcQty, err := u.validateUOMAndGetQty(item)
		if err != nil {
			return fmt.Errorf("item[%d]: %w", i, err)
		}

		var finishingIDs []uuid.UUID
		for _, f := range item.Finishings {
			finishingIDs = append(finishingIDs, f.ID)
		}

		var finishings []orderDomain.Finishing
		if len(finishingIDs) > 0 {
			var err error
			finishings, err = u.orderRepo.FindFinishingsByIDs(ctx, finishingIDs)
			if err != nil {
				return fmt.Errorf("failed to fetch finishings for item %d: %w", i, err)
			}
		}
		item.Finishings = finishings

		var finishingCost float64
		for _, f := range finishings {
			finishingCost += f.Price
		}

		qtyInt := int(calcQty)
		if qtyInt < 1 {
			qtyInt = 1
		}

		var unitPrice float64
		if item.PricePerUnit > 0 {
			unitPrice = item.PricePerUnit
		} else {
			priceRes, err := u.productRepo.CheckPrice(ctx, item.ProductVariantID, customerLevelID, qtyInt)
			if err != nil {
				return fmt.Errorf("failed to check price tier for variant %s: %w", item.ProductVariantID, err)
			}
			unitPrice = priceRes.PricePerUnit
			item.PricePerUnit = unitPrice
		}

		item.AdditionalCost = finishingCost
		item.Subtotal = roundMoney((unitPrice * calcQty) + (finishingCost * float64(item.Quantity)))

		totalProductPrice += unitPrice * calcQty
		totalAdditionalCost += finishingCost * float64(item.Quantity)
	}

	order.TotalProductPrice = roundMoney(totalProductPrice)
	order.TotalAdditionalCost = roundMoney(totalAdditionalCost)
	order.GrandTotal = math.Round(order.TotalProductPrice + order.TotalAdditionalCost)

	// Generate JOB Number
	jobPrefix := orderDomain.JobPrefix
	numberDate := time.Now()
	if backdate != nil {
		jobPrefix = orderDomain.JobPrefixRepair
		numberDate = *backdate
		order.CreatedAt = *backdate
	}
	dateStr := numberDate.Format("20060102")
	seq, err := u.orderRepo.GetNextJobSeq(ctx, jobPrefix, dateStr)
	if err != nil {
		return fmt.Errorf("failed to generate job number: %w", err)
	}
	order.JobNumber = fmt.Sprintf("%s/%s/%04d", jobPrefix, dateStr, seq)

	return u.orderRepo.Create(ctx, order)
}

func (u *orderUsecase) SaveDraft(ctx context.Context, order *orderDomain.Order) error {
	return u.createOrder(ctx, order, orderDomain.StatusDraft, nil)
}

func (u *orderUsecase) SubmitToCashier(ctx context.Context, order *orderDomain.Order) error {
	return u.createOrder(ctx, order, orderDomain.StatusPendingPayment, nil)
}

func (u *orderUsecase) SubmitExistingToCashier(ctx context.Context, orderID uuid.UUID) error {
	order, err := u.orderRepo.FindByID(ctx, orderID)
	if err != nil {
		return fmt.Errorf("order not found: %w", err)
	}

	if order.Status != orderDomain.StatusDraft {
		return fmt.Errorf("cannot submit order in %s status, only DRAFT status allowed", order.Status)
	}

	order.Status = orderDomain.StatusPendingPayment
	return u.orderRepo.Update(ctx, order)
}

func (u *orderUsecase) FindByID(ctx context.Context, id uuid.UUID) (*orderDomain.Order, error) {
	return u.orderRepo.FindByID(ctx, id)
}

func (u *orderUsecase) FindAll(ctx context.Context, params request.PaginationParam, statuses []string, paymentStatuses []string, paymentMethods []string, designerID *uuid.UUID, cashierID *uuid.UUID, search string, startDate *time.Time, endDate *time.Time, customerType string, dateBy string, categoryID *uuid.UUID, isInvoiced *bool) ([]orderDomain.Order, int64, error) {
	return u.orderRepo.FindAll(ctx, params, statuses, paymentStatuses, paymentMethods, designerID, cashierID, search, startDate, endDate, customerType, dateBy, categoryID, isInvoiced)
}

func (u *orderUsecase) ProcessPayment(
	ctx context.Context,
	orderID uuid.UUID,
	cashierID uuid.UUID,
	resellerID *uuid.UUID,
	customerName string,
	customerPhone string,
	payments []orderDomain.PaymentItem,
	itemPrices []orderDomain.OrderItemPrice,
) (*orderDomain.Order, error) {
	return u.processPayment(ctx, orderID, cashierID, resellerID, customerName, customerPhone, payments, itemPrices, nil)
}

// processPayment holds the payment logic. backdate is nil for normal payments;
// for data-repair orders it is the real transaction time, used for the INV-R
// number, invoiced_at, payment and cash flow dates, and the order goes straight
// to its final status (the goods were already handed over).
func (u *orderUsecase) processPayment(
	ctx context.Context,
	orderID uuid.UUID,
	cashierID uuid.UUID,
	resellerID *uuid.UUID,
	customerName string,
	customerPhone string,
	payments []orderDomain.PaymentItem,
	itemPrices []orderDomain.OrderItemPrice,
	backdate *time.Time,
) (*orderDomain.Order, error) {
	order, err := u.orderRepo.FindByID(ctx, orderID)
	if err != nil {
		return nil, fmt.Errorf("order not found: %w", err)
	}

	if order.Status != orderDomain.StatusPendingPayment {
		return nil, fmt.Errorf("order is not in PENDING_PAYMENT status, current: %s", order.Status)
	}
	if err := checkRepairPayment(order, backdate); err != nil {
		return nil, err
	}

	var amountPaid float64
	var hasTempo bool
	for _, p := range payments {
		if p.AmountPaid < 0 {
			return nil, errors.New("payment amount must be greater than or equal to 0")
		}
		amountPaid += p.AmountPaid
		if p.PaymentMethod == "tempo" {
			hasTempo = true
		}
	}
	amountPaid = roundMoney(amountPaid)

	// Set Cashier ID
	order.CashierID = &cashierID

	// Determine Customer Level
	var customerLevelID uuid.UUID
	var isReseller bool
	if resellerID != nil && *resellerID != uuid.Nil {
		reseller, err := u.resellerRepo.FindByID(ctx, *resellerID)
		if err != nil {
			return nil, fmt.Errorf("failed to find reseller: %w", err)
		}
		if reseller.CustomerLevelID != nil {
			customerLevelID = *reseller.CustomerLevelID
		} else {
			// Fallback default reseller level UUID
			customerLevelID = uuid.MustParse("d2c67ef8-82e4-4d8b-968b-5a1e2f5b6154")
		}
		order.ResellerID = resellerID
		isReseller = true
	} else {
		// Default End User level UUID
		customerLevelID = uuid.MustParse("b3c8f3a3-b26a-4638-b7f2-841a54774844")
		order.ResellerID = nil
	}

	// Update denormalized customer info
	order.CustomerName = &customerName
	order.CustomerPhone = &customerPhone

	// Build map of item price overrides from request
	priceOverrideMap := make(map[uuid.UUID]float64)
	for _, ip := range itemPrices {
		if ip.PricePerUnit >= 0 {
			priceOverrideMap[ip.ID] = ip.PricePerUnit
		}
	}

	// Recalculate Pricing
	var totalProductPrice float64
	var totalAdditionalCost float64

	for i := range order.OrderItems {
		item := &order.OrderItems[i]

		calcQty, err := u.validateUOMAndGetQty(item)
		if err != nil {
			return nil, fmt.Errorf("item[%d] validation failed: %w", i, err)
		}

		// Calculate total finishing cost
		var finishingCost float64
		for _, f := range item.Finishings {
			finishingCost += f.Price
		}

		var unitPrice float64
		if overridePrice, exists := priceOverrideMap[item.ID]; exists {
			unitPrice = overridePrice
		} else if len(priceOverrideMap) == 0 && item.PricePerUnit > 0 && (resellerID == nil || (order.ResellerID != nil && *order.ResellerID == *resellerID)) {
			unitPrice = item.PricePerUnit
		} else {
			// Check unit price from price tiers
			qtyInt := int(calcQty)
			if qtyInt < 1 {
				qtyInt = 1
			}
			priceRes, err := u.productRepo.CheckPrice(ctx, item.ProductVariantID, customerLevelID, qtyInt)
			if err != nil {
				return nil, fmt.Errorf("failed to check price tier for variant %s: %w", item.ProductVariantID, err)
			}
			unitPrice = priceRes.PricePerUnit
		}

		item.PricePerUnit = unitPrice
		item.AdditionalCost = finishingCost
		item.Subtotal = roundMoney((unitPrice * calcQty) + (finishingCost * float64(item.Quantity)))

		totalProductPrice += unitPrice * calcQty
		totalAdditionalCost += finishingCost * float64(item.Quantity)
	}

	totalProductPrice = roundMoney(totalProductPrice)
	totalAdditionalCost = roundMoney(totalAdditionalCost)
	grandTotal := math.Round(totalProductPrice + totalAdditionalCost)
	order.TotalProductPrice = totalProductPrice
	order.TotalAdditionalCost = totalAdditionalCost
	order.GrandTotal = grandTotal

	// If total payments exceed grandTotal (e.g. cash overpayment with change returned to customer),
	// clamp amountPaid to grandTotal and deduct excess from the cash payment
	if amountPaid > grandTotal {
		excess := roundMoney(amountPaid - grandTotal)
		for i := range payments {
			if strings.EqualFold(payments[i].PaymentMethod, "cash") && payments[i].AmountPaid >= excess {
				payments[i].AmountPaid = roundMoney(payments[i].AmountPaid - excess)
				excess = 0
				break
			}
		}
		if excess > 0 {
			for i := len(payments) - 1; i >= 0; i-- {
				if payments[i].AmountPaid >= excess {
					payments[i].AmountPaid = roundMoney(payments[i].AmountPaid - excess)
					break
				}
			}
		}
		amountPaid = grandTotal
	}
	order.AmountPaid = amountPaid

	// Calculate Payment Status dynamically
	if amountPaid >= grandTotal || (grandTotal-amountPaid) <= 0.01 {
		order.PaymentStatus = orderDomain.PaymentStatusPaid
	} else if amountPaid > 0 {
		order.PaymentStatus = orderDomain.PaymentStatusPartialPaid
	} else {
		order.PaymentStatus = orderDomain.PaymentStatusUnpaid
	}

	// Check Credit Limit if this is Tempo/Hutang (Unpaid or Partial Paid)
	isTempo := hasTempo || order.PaymentStatus == orderDomain.PaymentStatusUnpaid || order.PaymentStatus == orderDomain.PaymentStatusPartialPaid
	if isTempo && isReseller {
		// Fetch Reseller for Credit Limit validation
		reseller, err := u.resellerRepo.FindByID(ctx, *resellerID)
		if err != nil {
			return nil, fmt.Errorf("failed to find reseller for credit limit validation: %w", err)
		}

		// 1. Get all other outstanding orders for this reseller (UNPAID or PARTIAL_PAID status)
		// Custom query params to pull all outstanding reseller orders
		var params request.PaginationParam
		params.Limit = 1000 // Pull a large amount to sum safely
		params.Page = 1

		orders, _, err := u.orderRepo.FindAll(ctx, params, []string{
			orderDomain.StatusInProduction,
			orderDomain.StatusReadyForPickup,
		}, nil, nil, nil, nil, "", nil, nil, "", "", nil, nil)
		if err != nil {
			return nil, fmt.Errorf("failed to fetch outstanding orders for credit limit validation: %w", err)
		}

		var outstandingDebt float64
		for _, o := range orders {
			if o.ResellerID != nil && *o.ResellerID == *resellerID {
				if o.PaymentStatus == orderDomain.PaymentStatusUnpaid || o.PaymentStatus == orderDomain.PaymentStatusPartialPaid {
					outstandingDebt += (o.GrandTotal - o.AmountPaid)
				}
			}
		}

		// Calculate potential new debt including this order
		newDebt := grandTotal - amountPaid
		if newDebt < 0.01 {
			newDebt = 0
		}
		newPotentialDebt := outstandingDebt + newDebt
		if newPotentialDebt > reseller.CreditLimit {
			return nil, fmt.Errorf("Credit limit exceeded. Limit: %.2f, Outstanding: %.2f, New Order Debt: %.2f", 
				reseller.CreditLimit, outstandingDebt, newDebt)
		}
	}

	// Transition to production
	order.Status = orderDomain.StatusInProduction

	// Generate INV Number
	now := time.Now()
	invPrefix := orderDomain.InvPrefix
	if backdate != nil {
		now = *backdate
		invPrefix = orderDomain.InvPrefixRepair
		// Data-repair: goods were already handed over. COMPLETED requires PAID
		// (same rule as UpdateStatus); unpaid ones wait at READY_FOR_PICKUP.
		if order.PaymentStatus == orderDomain.PaymentStatusPaid {
			order.Status = orderDomain.StatusCompleted
		} else {
			order.Status = orderDomain.StatusReadyForPickup
		}
	}
	if order.InvoicedAt == nil {
		order.InvoicedAt = &now
	}
	monthStr := now.Format("200601")
	seq, err := u.orderRepo.GetNextInvSeq(ctx, invPrefix, monthStr)
	if err != nil {
		return nil, fmt.Errorf("failed to generate invoice number: %w", err)
	}
	invNo := fmt.Sprintf("%s/%s/%05d", invPrefix, monthStr, seq)
	order.InvoiceNumber = &invNo

	err = u.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Re-check status under row lock: a concurrent request for the same
		// order waits here, then sees IN_PRODUCTION and is rejected.
		locked, err := lockOrderForPayment(ctx, tx, order.ID)
		if err != nil {
			return err
		}
		if locked.Status != orderDomain.StatusPendingPayment {
			return fmt.Errorf("order is not in PENDING_PAYMENT status, current: %s", locked.Status)
		}

		if amountPaid > 0 {
			var paymentType string
			if amountPaid >= grandTotal || (grandTotal-amountPaid) <= 0.01 {
				paymentType = "FULL_PAYMENT"
			} else {
				paymentType = "DOWN_PAYMENT"
			}

			for _, p := range payments {
				if p.AmountPaid > 0 {
					initialPayment := &orderDomain.OrderPayment{
						OrderID:       order.ID,
						CashierID:     cashierID,
						Amount:        p.AmountPaid,
						PaymentMethod: p.PaymentMethod,
						PaymentType:   paymentType,
					}
					if backdate != nil {
						initialPayment.CreatedAt = *backdate
					}
					if err := tx.Create(initialPayment).Error; err != nil {
						return fmt.Errorf("failed to create payment log: %w", err)
					}

					// Lock CashAccount and update balance
					acc, err := u.cashFlowRepo.FindAccountByNameWithLock(ctx, tx, p.PaymentMethod)
					if err != nil {
						return fmt.Errorf("failed to find cash account %s: %w", p.PaymentMethod, err)
					}
					acc.Balance += p.AmountPaid
					if err := u.cashFlowRepo.UpdateAccount(ctx, tx, acc); err != nil {
						return fmt.Errorf("failed to update cash account balance: %w", err)
					}

					desc := fmt.Sprintf("Pembayaran Order %s (%s)", order.JobNumber, paymentType)
					if order.InvoiceNumber != nil {
						desc = fmt.Sprintf("Pembayaran Invoice %s (%s)", *order.InvoiceNumber, paymentType)
					}
					cf := &cashFlowDomain.CashFlow{
						ID:              uuid.New(),
						TransactionDate: now,
						ReferenceType:   cashFlowDomain.RefOrderPayment,
						ReferenceID:     &initialPayment.ID,
						Type:            cashFlowDomain.TypeDebit,
						Amount:          p.AmountPaid,
						PaymentMethod:   p.PaymentMethod,
						Description:     &desc,
						CustomerName:    order.CustomerName,
						InvoiceNumber:   order.InvoiceNumber,
						CashierID:       cashierID,
					}
					if err := u.cashFlowRepo.CreateTx(ctx, tx, cf); err != nil {
						return fmt.Errorf("failed to create cash flow record: %w", err)
					}
				}
			}
		}

		// Persist updated price_per_unit, additional_cost, and subtotal to order_items
		for _, item := range order.OrderItems {
			if err := tx.Model(&orderDomain.OrderItem{}).
				Where("id = ?", item.ID).
				Updates(map[string]any{
					"price_per_unit":  item.PricePerUnit,
					"additional_cost": item.AdditionalCost,
					"subtotal":        item.Subtotal,
				}).Error; err != nil {
				return fmt.Errorf("failed to update order item %s: %w", item.ID, err)
			}
		}

		if err := tx.Save(order).Error; err != nil {
			return fmt.Errorf("failed to save payment: %w", err)
		}
		return nil
	})

	if err != nil {
		return nil, err
	}

	// Fetch updated order to preload relation like Cashier
	updatedOrder, err := u.orderRepo.FindByID(ctx, order.ID)
	if err == nil {
		return updatedOrder, nil
	}

	return order, nil
}

func (u *orderUsecase) CreateFinishing(ctx context.Context, finishing *orderDomain.Finishing) error {
	return u.orderRepo.CreateFinishing(ctx, finishing)
}

func (u *orderUsecase) FindAllFinishings(ctx context.Context) ([]orderDomain.Finishing, error) {
	return u.orderRepo.FindAllFinishings(ctx)
}

func (u *orderUsecase) GetSPKByID(ctx context.Context, id uuid.UUID) (*orderDomain.Order, error) {
	return u.orderRepo.FindByIDWithCategoryPreload(ctx, id)
}

func (u *orderUsecase) Repay(
	ctx context.Context,
	orderID uuid.UUID,
	cashierID uuid.UUID,
	payments []orderDomain.PaymentItem,
) (*orderDomain.Order, error) {
	return u.repay(ctx, orderID, cashierID, payments, nil)
}

// repay holds the repayment logic. backdate is nil for normal repayments; for
// data-repair it is the real payment time, used for the payment and cash flow
// dates. A data-repair order that becomes fully paid is completed.
func (u *orderUsecase) repay(
	ctx context.Context,
	orderID uuid.UUID,
	cashierID uuid.UUID,
	payments []orderDomain.PaymentItem,
	backdate *time.Time,
) (*orderDomain.Order, error) {
	order, err := u.orderRepo.FindByID(ctx, orderID)
	if err != nil {
		return nil, fmt.Errorf("order not found: %w", err)
	}

	// Order must not be in DRAFT, PENDING_PAYMENT, CANCELLED, or REFUND
	if order.Status == orderDomain.StatusDraft ||
		order.Status == orderDomain.StatusPendingPayment ||
		order.Status == orderDomain.StatusCancelled ||
		order.Status == orderDomain.StatusRefund {
		return nil, fmt.Errorf("cannot process repayment for order in %s status", order.Status)
	}

	var amountPaid float64
	for _, p := range payments {
		if p.AmountPaid <= 0 {
			return nil, errors.New("payment amount must be greater than 0")
		}
		amountPaid += p.AmountPaid
	}
	amountPaid = roundMoney(amountPaid)

	if amountPaid <= 0 {
		return nil, errors.New("total payment amount must be greater than 0")
	}

	err = u.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Validate against the order row locked inside this transaction, so a
		// concurrent repayment for the same order waits and then sees the
		// updated amount_paid instead of the stale copy read above.
		locked, err := lockOrderForPayment(ctx, tx, order.ID)
		if err != nil {
			return err
		}
		if locked.Status == orderDomain.StatusDraft ||
			locked.Status == orderDomain.StatusPendingPayment ||
			locked.Status == orderDomain.StatusCancelled ||
			locked.Status == orderDomain.StatusRefund {
			return fmt.Errorf("cannot process repayment for order in %s status", locked.Status)
		}

		remainingDebt := roundMoney(locked.GrandTotal - locked.AmountPaid)
		if amountPaid > remainingDebt && (amountPaid-remainingDebt) > 0.01 {
			return fmt.Errorf("payment amount (%.2f) exceeds remaining debt (%.2f)", amountPaid, remainingDebt)
		}

		// Update order amount paid
		order.AmountPaid = roundMoney(locked.AmountPaid + amountPaid)

		// Recalculate Payment Status
		if order.AmountPaid >= locked.GrandTotal || (locked.GrandTotal-order.AmountPaid) <= 0.01 {
			order.PaymentStatus = orderDomain.PaymentStatusPaid
		} else {
			order.PaymentStatus = orderDomain.PaymentStatusPartialPaid
		}

		// Create payment logs
		for _, p := range payments {
			if p.AmountPaid > 0 {
				payment := &orderDomain.OrderPayment{
					OrderID:       order.ID,
					CashierID:     cashierID,
					Amount:        p.AmountPaid,
					PaymentMethod: p.PaymentMethod,
					PaymentType:   "REPAYMENT",
				}
				if backdate != nil {
					payment.CreatedAt = *backdate
				}
				if err := tx.Create(payment).Error; err != nil {
					return fmt.Errorf("failed to create payment log: %w", err)
				}

				// Lock CashAccount and update balance
				acc, err := u.cashFlowRepo.FindAccountByNameWithLock(ctx, tx, p.PaymentMethod)
				if err != nil {
					return fmt.Errorf("failed to find cash account %s: %w", p.PaymentMethod, err)
				}
				acc.Balance += p.AmountPaid
				if err := u.cashFlowRepo.UpdateAccount(ctx, tx, acc); err != nil {
					return fmt.Errorf("failed to update cash account balance: %w", err)
				}

				// Create cash flow entry (General Ledger)
				desc := fmt.Sprintf("Pelunasan Order %s", order.JobNumber)
				if order.InvoiceNumber != nil {
					desc = fmt.Sprintf("Pelunasan Invoice %s", *order.InvoiceNumber)
				}
				cfDate := time.Now()
				if backdate != nil {
					cfDate = *backdate
				}
				cf := &cashFlowDomain.CashFlow{
					ID:              uuid.New(),
					TransactionDate: cfDate,
					ReferenceType:   cashFlowDomain.RefOrderPayment,
					ReferenceID:     &payment.ID,
					Type:            cashFlowDomain.TypeDebit,
					Amount:          p.AmountPaid,
					PaymentMethod:   p.PaymentMethod,
					Description:     &desc,
					CustomerName:    order.CustomerName,
					InvoiceNumber:   order.InvoiceNumber,
					CashierID:       cashierID,
				}
				if err := u.cashFlowRepo.CreateTx(ctx, tx, cf); err != nil {
					return fmt.Errorf("failed to create cash flow record: %w", err)
				}
			}
		}

		// Update only the payment columns: the rest of `order` was read before
		// the lock and saving it whole could overwrite concurrent changes.
		updates := map[string]any{
			"amount_paid":    order.AmountPaid,
			"payment_status": order.PaymentStatus,
		}
		// Data-repair: goods were already handed over, so a now fully paid
		// order waiting at READY_FOR_PICKUP is completed.
		if backdate != nil && order.PaymentStatus == orderDomain.PaymentStatusPaid &&
			locked.Status == orderDomain.StatusReadyForPickup {
			updates["status"] = orderDomain.StatusCompleted
		}
		if err := tx.Model(&orderDomain.Order{}).
			Where("id = ?", order.ID).
			Updates(updates).Error; err != nil {
			return fmt.Errorf("failed to save repayment: %w", err)
		}
		return nil
	})

	if err != nil {
		return nil, err
	}

	// Fetch updated order to preload relation like Cashier & Payments
	updatedOrder, err := u.orderRepo.FindByID(ctx, order.ID)
	if err == nil {
		return updatedOrder, nil
	}

	return order, nil
}

func (u *orderUsecase) UpdateStatus(ctx context.Context, id uuid.UUID, newStatus string) (*orderDomain.Order, error) {
	order, err := u.orderRepo.FindByID(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("order not found: %w", err)
	}

	currentStatus := order.Status
	if currentStatus == newStatus {
		return order, nil
	}

	allowed := false
	switch currentStatus {
	case orderDomain.StatusDraft:
		if newStatus == orderDomain.StatusPendingPayment || newStatus == orderDomain.StatusCancelled {
			allowed = true
		}
	case orderDomain.StatusPendingPayment:
		if newStatus == orderDomain.StatusDraft || newStatus == orderDomain.StatusCancelled {
			allowed = true
		}
	case orderDomain.StatusInProduction:
		if newStatus == orderDomain.StatusReadyForPickup || newStatus == orderDomain.StatusCancelled {
			allowed = true
		}
	case orderDomain.StatusReadyForPickup:
		if newStatus == orderDomain.StatusCompleted || newStatus == orderDomain.StatusCancelled {
			allowed = true
		}
	}

	if !allowed {
		return nil, fmt.Errorf("invalid status transition from %s to %s", currentStatus, newStatus)
	}

	if newStatus == orderDomain.StatusCompleted {
		if order.PaymentStatus != orderDomain.PaymentStatusPaid {
			return nil, fmt.Errorf("cannot complete order: payment status is %s, must be PAID", order.PaymentStatus)
		}
	}

	if newStatus == orderDomain.StatusCancelled {
		if order.AmountPaid > 0 || order.PaymentStatus != orderDomain.PaymentStatusUnpaid {
			return nil, fmt.Errorf("cannot cancel order: payment has already been made, please use refund instead")
		}
		now := time.Now()
		order.CancelledAt = &now
	}

	order.Status = newStatus
	if err := u.orderRepo.Update(ctx, order); err != nil {
		return nil, fmt.Errorf("failed to update order status: %w", err)
	}

	updatedOrder, err := u.orderRepo.FindByID(ctx, order.ID)
	if err == nil {
		return updatedOrder, nil
	}
	return order, nil
}

func (u *orderUsecase) UpdateDraft(ctx context.Context, id uuid.UUID, orderReq *orderDomain.Order) (*orderDomain.Order, error) {
	order, err := u.orderRepo.FindByID(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("order not found: %w", err)
	}

	if order.Status != orderDomain.StatusDraft && order.Status != orderDomain.StatusPendingPayment {
		return nil, fmt.Errorf("cannot update order in %s status, only DRAFT and PENDING_PAYMENT status allowed", order.Status)
	}

	order.ResellerID = orderReq.ResellerID
	order.CustomerName = orderReq.CustomerName
	order.CustomerPhone = orderReq.CustomerPhone
	order.Notes = orderReq.Notes
	order.Deadline = orderReq.Deadline

	var customerLevelID uuid.UUID
	if order.ResellerID != nil && *order.ResellerID != uuid.Nil {
		reseller, err := u.resellerRepo.FindByID(ctx, *order.ResellerID)
		if err != nil {
			return nil, fmt.Errorf("failed to find reseller: %w", err)
		}
		if reseller.CustomerLevelID != nil {
			customerLevelID = *reseller.CustomerLevelID
		} else {
			customerLevelID = uuid.MustParse("d2c67ef8-82e4-4d8b-968b-5a1e2f5b6154")
		}
	} else {
		customerLevelID = uuid.MustParse("b3c8f3a3-b26a-4638-b7f2-841a54774844")
	}

	var totalProductPrice float64
	var totalAdditionalCost float64

	for i := range orderReq.OrderItems {
		item := &orderReq.OrderItems[i]

		calcQty, err := u.validateUOMAndGetQty(item)
		if err != nil {
			return nil, fmt.Errorf("item[%d]: %w", i, err)
		}

		var finishingIDs []uuid.UUID
		for _, f := range item.Finishings {
			finishingIDs = append(finishingIDs, f.ID)
		}

		var finishings []orderDomain.Finishing
		if len(finishingIDs) > 0 {
			var err error
			finishings, err = u.orderRepo.FindFinishingsByIDs(ctx, finishingIDs)
			if err != nil {
				return nil, fmt.Errorf("failed to fetch finishings for item %d: %w", i, err)
			}
		}
		item.Finishings = finishings

		var finishingCost float64
		for _, f := range finishings {
			finishingCost += f.Price
		}

		qtyInt := int(calcQty)
		if qtyInt < 1 {
			qtyInt = 1
		}

		var unitPrice float64
		if item.PricePerUnit > 0 {
			unitPrice = item.PricePerUnit
		} else {
			priceRes, err := u.productRepo.CheckPrice(ctx, item.ProductVariantID, customerLevelID, qtyInt)
			if err != nil {
				return nil, fmt.Errorf("failed to check price tier for variant %s: %w", item.ProductVariantID, err)
			}
			unitPrice = priceRes.PricePerUnit
			item.PricePerUnit = unitPrice
		}

		item.AdditionalCost = finishingCost
		item.Subtotal = roundMoney((unitPrice * calcQty) + (finishingCost * float64(item.Quantity)))

		totalProductPrice += unitPrice * calcQty
		totalAdditionalCost += finishingCost * float64(item.Quantity)
	}

	order.TotalProductPrice = roundMoney(totalProductPrice)
	order.TotalAdditionalCost = roundMoney(totalAdditionalCost)
	order.GrandTotal = math.Round(order.TotalProductPrice + order.TotalAdditionalCost)
	order.OrderItems = orderReq.OrderItems

	if err := u.orderRepo.ReplaceItems(ctx, order.ID, order.OrderItems); err != nil {
		return nil, fmt.Errorf("failed to update order items: %w", err)
	}

	if err := u.orderRepo.Update(ctx, order); err != nil {
		return nil, fmt.Errorf("failed to update order: %w", err)
	}

	updatedOrder, err := u.orderRepo.FindByID(ctx, order.ID)
	if err == nil {
		return updatedOrder, nil
	}
	return order, nil
}

func (u *orderUsecase) GetReportsWidgets(ctx context.Context, statuses []string, paymentStatuses []string, paymentMethods []string, designerID *uuid.UUID, cashierID *uuid.UUID, search string, startDate *time.Time, endDate *time.Time, customerType string, dateBy string) (*orderDomain.OrderReportsWidgetsRes, error) {
	return u.orderRepo.GetReportsWidgets(ctx, statuses, paymentStatuses, paymentMethods, designerID, cashierID, search, startDate, endDate, customerType, dateBy)
}

func (u *orderUsecase) GetSalesReportWidgets(ctx context.Context, statuses []string, paymentStatuses []string, paymentMethods []string, designerID *uuid.UUID, cashierID *uuid.UUID, search string, startDate *time.Time, endDate *time.Time, customerType string, dateBy string, categoryID *uuid.UUID) (*orderDomain.SalesReportWidgetsRes, error) {
	return u.orderRepo.GetSalesReportWidgets(ctx, statuses, paymentStatuses, paymentMethods, designerID, cashierID, search, startDate, endDate, customerType, dateBy, categoryID)
}

func (u *orderUsecase) GetSalesTrend(ctx context.Context, trendType string, statuses []string, paymentStatuses []string, paymentMethods []string, designerID *uuid.UUID, cashierID *uuid.UUID, search string, startDate *time.Time, endDate *time.Time, customerType string, dateBy string, categoryID *uuid.UUID) ([]orderDomain.SalesTrendItem, error) {
	return u.orderRepo.GetSalesTrend(ctx, trendType, statuses, paymentStatuses, paymentMethods, designerID, cashierID, search, startDate, endDate, customerType, dateBy, categoryID)
}

func (u *orderUsecase) GetCategorySales(ctx context.Context, startDate *time.Time, endDate *time.Time, dateBy string) ([]orderDomain.CategorySalesItem, error) {
	return u.orderRepo.GetCategorySales(ctx, startDate, endDate, dateBy)
}

func (u *orderUsecase) GetProductSales(ctx context.Context, params request.PaginationParam, statuses []string, paymentStatuses []string, paymentMethods []string, designerID *uuid.UUID, cashierID *uuid.UUID, search string, startDate *time.Time, endDate *time.Time, customerType string, dateBy string, categoryID *uuid.UUID) ([]orderDomain.ProductSalesItem, int64, error) {
	return u.orderRepo.GetProductSales(ctx, params, statuses, paymentStatuses, paymentMethods, designerID, cashierID, search, startDate, endDate, customerType, dateBy, categoryID)
}

func (u *orderUsecase) GetPaymentMethodSales(ctx context.Context, startDate *time.Time, endDate *time.Time) ([]orderDomain.PaymentMethodSalesItem, error) {
	return u.orderRepo.GetPaymentMethodSales(ctx, startDate, endDate)
}




func (u *orderUsecase) Refund(
	ctx context.Context,
	id uuid.UUID,
	cashierID uuid.UUID,
	paymentMethod string,
	amount float64,
	reason string,
) (*orderDomain.Order, error) {
	method := strings.ToLower(strings.TrimSpace(paymentMethod))
	if method != "cash" && method != "qris" && method != "transfer" {
		return nil, fmt.Errorf("invalid refund payment method %q: only cash, qris, transfer are supported", paymentMethod)
	}

	amount = roundMoney(amount)
	if amount <= 0 {
		return nil, errors.New("refund amount must be greater than 0")
	}

	reason = strings.TrimSpace(reason)

	err := u.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var order orderDomain.Order
		if err := tx.WithContext(ctx).
			Clauses(clause.Locking{Strength: "UPDATE"}).
			First(&order, "id = ?", id).Error; err != nil {
			return fmt.Errorf("order not found: %w", err)
		}

		if order.Status == orderDomain.StatusDraft {
			return errors.New("cannot refund draft order")
		}

		if order.Status == orderDomain.StatusCancelled {
			return errors.New("cannot refund cancelled order")
		}

		if order.Status == orderDomain.StatusRefund && order.AmountPaid <= 0.01 {
			return errors.New("order is already fully refunded")
		}

		if amount > order.AmountPaid && (amount-order.AmountPaid) > 0.01 {
			return fmt.Errorf("refund amount (%.2f) exceeds amount paid (%.2f)", amount, order.AmountPaid)
		}

		newAmountPaid := roundMoney(order.AmountPaid - amount)
		newGrandTotal := order.GrandTotal
		newPaymentStatus := orderDomain.PaymentStatusPartialPaid
		newStatus := order.Status

		if newAmountPaid <= 0.01 {
			newAmountPaid = 0
			newPaymentStatus = orderDomain.PaymentStatusUnpaid
			newStatus = orderDomain.StatusRefund
		} else {
			newGrandTotal = roundMoney(order.GrandTotal - amount)
			if newGrandTotal < 0 {
				newGrandTotal = 0
			}
			if newAmountPaid >= newGrandTotal || (newGrandTotal-newAmountPaid) <= 0.01 {
				newPaymentStatus = orderDomain.PaymentStatusPaid
			}
		}

		payment := &orderDomain.OrderPayment{
			OrderID:       order.ID,
			CashierID:     cashierID,
			Amount:        amount,
			PaymentMethod: method,
			PaymentType:   "REFUND",
		}
		if err := tx.Create(payment).Error; err != nil {
			return fmt.Errorf("failed to create payment log for refund: %w", err)
		}

		acc, err := u.cashFlowRepo.FindAccountByNameWithLock(ctx, tx, method)
		if err != nil {
			return fmt.Errorf("failed to find cash account %s: %w", method, err)
		}
		acc.Balance -= amount
		if err := u.cashFlowRepo.UpdateAccount(ctx, tx, acc); err != nil {
			return fmt.Errorf("failed to update cash account balance: %w", err)
		}

		desc := fmt.Sprintf("Refund Order %s", order.JobNumber)
		if order.InvoiceNumber != nil {
			desc = fmt.Sprintf("Refund Invoice %s", *order.InvoiceNumber)
		}
		if reason != "" {
			desc = fmt.Sprintf("%s (%s)", desc, reason)
		}

		cf := &cashFlowDomain.CashFlow{
			ID:              uuid.New(),
			TransactionDate: time.Now(),
			ReferenceType:   cashFlowDomain.RefRefund,
			ReferenceID:     &payment.ID,
			Type:            cashFlowDomain.TypeCredit,
			Amount:          amount,
			PaymentMethod:   method,
			Description:     &desc,
			CustomerName:    order.CustomerName,
			InvoiceNumber:   order.InvoiceNumber,
			CashierID:       cashierID,
		}
		if err := u.cashFlowRepo.CreateTx(ctx, tx, cf); err != nil {
			return fmt.Errorf("failed to create cash flow record: %w", err)
		}

		if err := tx.Model(&orderDomain.Order{}).
			Where("id = ?", order.ID).
			Updates(map[string]any{
				"grand_total":    newGrandTotal,
				"amount_paid":    newAmountPaid,
				"payment_status": newPaymentStatus,
				"status":         newStatus,
			}).Error; err != nil {
			return fmt.Errorf("failed to save refunded order: %w", err)
		}
		return nil
	})

	if err != nil {
		return nil, err
	}

	return u.orderRepo.FindByID(ctx, id)
}

func (u *orderUsecase) Cancel(ctx context.Context, id uuid.UUID, reason string) (*orderDomain.Order, error) {
	order, err := u.orderRepo.FindByID(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("order not found: %w", err)
	}

	if order.Status == orderDomain.StatusCancelled {
		return nil, errors.New("order is already cancelled")
	}

	if order.Status == orderDomain.StatusCompleted {
		return nil, errors.New("cannot cancel order: order is already completed")
	}

	if order.Status == orderDomain.StatusRefund {
		return nil, errors.New("cannot cancel order: order is already refunded")
	}

	if order.AmountPaid > 0 || order.PaymentStatus != orderDomain.PaymentStatusUnpaid {
		return nil, errors.New("cannot cancel order: payment has already been made, please use refund instead")
	}

	now := time.Now()
	order.Status = orderDomain.StatusCancelled
	order.CancelReason = &reason
	order.CancelledAt = &now

	if err := u.orderRepo.Update(ctx, order); err != nil {
		return nil, fmt.Errorf("failed to cancel order: %w", err)
	}

	updatedOrder, err := u.orderRepo.FindByID(ctx, order.ID)
	if err == nil {
		return updatedOrder, nil
	}
	return order, nil
}

func (u *orderUsecase) MergeOrder(ctx context.Context, targetOrderID uuid.UUID, sourceOrderID uuid.UUID) (*orderDomain.Order, error) {
	if targetOrderID == sourceOrderID {
		return nil, errors.New("cannot merge order into itself")
	}

	targetOrder, err := u.orderRepo.FindByID(ctx, targetOrderID)
	if err != nil {
		return nil, fmt.Errorf("target order not found: %w", err)
	}

	if targetOrder.Status != orderDomain.StatusDraft && targetOrder.Status != orderDomain.StatusPendingPayment {
		return nil, fmt.Errorf("target order is in %s status, only DRAFT or PENDING_PAYMENT allowed", targetOrder.Status)
	}

	sourceOrder, err := u.orderRepo.FindByID(ctx, sourceOrderID)
	if err != nil {
		return nil, fmt.Errorf("source order not found: %w", err)
	}

	if sourceOrder.Status != orderDomain.StatusDraft && sourceOrder.Status != orderDomain.StatusPendingPayment {
		return nil, fmt.Errorf("source order is in %s status, only DRAFT or PENDING_PAYMENT allowed", sourceOrder.Status)
	}

	// Combine items
	combinedItems := make([]orderDomain.OrderItem, 0, len(targetOrder.OrderItems)+len(sourceOrder.OrderItems))
	combinedItems = append(combinedItems, targetOrder.OrderItems...)

	for _, srcItem := range sourceOrder.OrderItems {
		newItem := srcItem
		newItem.ID = uuid.Nil
		newItem.OrderID = targetOrder.ID
		combinedItems = append(combinedItems, newItem)
	}

	targetOrder.OrderItems = combinedItems

	updatedTarget, err := u.UpdateDraft(ctx, targetOrderID, targetOrder)
	if err != nil {
		return nil, fmt.Errorf("failed to update target order with merged items: %w", err)
	}

	// Cancel source order with merge reason
	reason := fmt.Sprintf("Digabungkan ke pesanan %s", targetOrder.JobNumber)
	if _, err := u.Cancel(ctx, sourceOrderID, reason); err != nil {
		return nil, fmt.Errorf("failed to cancel source order: %w", err)
	}

	return updatedTarget, nil
}

func (u *orderUsecase) UpdatePaymentMethod(ctx context.Context, orderID uuid.UUID, paymentID uuid.UUID, newPaymentMethod string) (*orderDomain.Order, error) {
	newMethod := strings.ToLower(strings.TrimSpace(newPaymentMethod))
	if newMethod != "cash" && newMethod != "qris" && newMethod != "transfer" {
		return nil, fmt.Errorf("metode pembayaran tidak valid: hanya cash, qris, transfer yang didukung")
	}

	order, err := u.orderRepo.FindByID(ctx, orderID)
	if err != nil {
		return nil, fmt.Errorf("order tidak ditemukan: %w", err)
	}

	payment, err := u.orderRepo.FindPaymentByID(ctx, paymentID)
	if err != nil {
		return nil, fmt.Errorf("pembayaran tidak ditemukan: %w", err)
	}

	if payment.OrderID != orderID {
		return nil, errors.New("pembayaran bukan milik order ini")
	}

	oldMethod := strings.ToLower(strings.TrimSpace(payment.PaymentMethod))
	if oldMethod == newMethod {
		return order, nil
	}

	if oldMethod != "cash" && oldMethod != "qris" && oldMethod != "transfer" {
		return nil, fmt.Errorf("metode pembayaran saat ini (%s) tidak dapat dimutasi otomatis", oldMethod)
	}

	err = u.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Deadlock prevention: sort account names alphabetically before acquiring row locks
		firstAccName, secondAccName := oldMethod, newMethod
		if firstAccName > secondAccName {
			firstAccName, secondAccName = newMethod, oldMethod
		}

		acc1, err := u.cashFlowRepo.FindAccountByNameWithLock(ctx, tx, firstAccName)
		if err != nil {
			return fmt.Errorf("gagal menemukan akun kas %s: %w", firstAccName, err)
		}
		acc2, err := u.cashFlowRepo.FindAccountByNameWithLock(ctx, tx, secondAccName)
		if err != nil {
			return fmt.Errorf("gagal menemukan akun kas %s: %w", secondAccName, err)
		}

		var oldAcc, newAcc *cashFlowDomain.CashAccount
		if oldMethod == acc1.Name {
			oldAcc = acc1
			newAcc = acc2
		} else {
			oldAcc = acc2
			newAcc = acc1
		}

		// Update balances according to payment type
		if payment.PaymentType == "REFUND" {
			oldAcc.Balance = roundMoney(oldAcc.Balance + payment.Amount)
			newAcc.Balance = roundMoney(newAcc.Balance - payment.Amount)
		} else {
			oldAcc.Balance = roundMoney(oldAcc.Balance - payment.Amount)
			newAcc.Balance = roundMoney(newAcc.Balance + payment.Amount)
		}

		if err := u.cashFlowRepo.UpdateAccount(ctx, tx, oldAcc); err != nil {
			return fmt.Errorf("gagal memperbarui saldo akun %s: %w", oldAcc.Name, err)
		}
		if err := u.cashFlowRepo.UpdateAccount(ctx, tx, newAcc); err != nil {
			return fmt.Errorf("gagal memperbarui saldo akun %s: %w", newAcc.Name, err)
		}

		// Update order_payments
		payment.PaymentMethod = newMethod
		if err := u.orderRepo.UpdatePayment(ctx, tx, payment); err != nil {
			return fmt.Errorf("gagal memperbarui metode bayar pembayaran: %w", err)
		}

		// Update cash_flows
		refType := cashFlowDomain.RefOrderPayment
		if payment.PaymentType == "REFUND" {
			refType = cashFlowDomain.RefRefund
		}
		if err := u.cashFlowRepo.UpdatePaymentMethodByRef(ctx, tx, refType, payment.ID, newMethod); err != nil {
			return fmt.Errorf("gagal memperbarui catatan cash flow: %w", err)
		}

		return nil
	})

	if err != nil {
		return nil, err
	}

	return u.orderRepo.FindByID(ctx, orderID)
}




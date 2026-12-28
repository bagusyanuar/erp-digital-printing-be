package http

// Temporary data-repair endpoint: re-enter outage transactions as backdated
// orders. Remove together with usecase/data_repair.go and its route.

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/bagusyanuar/erp-digital-printing-be/internal/order/delivery/http/dto"
	"github.com/bagusyanuar/erp-digital-printing-be/internal/order/domain"
	"github.com/bagusyanuar/erp-digital-printing-be/pkg/response"
	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
)

// DataRepairRole is the only role allowed to create backdated orders.
const DataRepairRole = "data-repair"

var wib = time.FixedZone("WIB", 7*60*60)

type dataRepairOrderReq struct {
	dto.CreateOrderReq
	// Real time of the transaction, WIB, e.g. "2026-12-15T14:30".
	TransactionDate string               `json:"transaction_date"`
	Payments        []dto.PaymentItemReq `json:"payments"`
}

func hasRole(c fiber.Ctx, role string) bool {
	roles, _ := c.Locals("roles").([]string)
	for _, r := range roles {
		if strings.EqualFold(strings.TrimSpace(r), role) {
			return true
		}
	}
	return false
}

func parseWIB(val string) (time.Time, error) {
	val = strings.TrimSpace(val)
	if t, err := time.Parse(time.RFC3339, val); err == nil {
		return t, nil
	}
	for _, layout := range []string{"2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02 15:04:05", "2006-01-02 15:04"} {
		if t, err := time.ParseInLocation(layout, val, wib); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("invalid transaction_date %q, use YYYY-MM-DDTHH:MM (WIB)", val)
}

// validateDataRepairReq checks the request by hand: struct validate tags are
// not enforced anywhere in this app.
func validateDataRepairReq(req *dataRepairOrderReq) error {
	if len(req.Items) == 0 {
		return errors.New("items is required")
	}
	for i, it := range req.Items {
		if it.ProductVariantID == uuid.Nil {
			return fmt.Errorf("items[%d].product_variant_id is required", i)
		}
		if it.Quantity <= 0 {
			return fmt.Errorf("items[%d].quantity must be greater than 0", i)
		}
		if it.PricePerUnit != nil && *it.PricePerUnit < 0 {
			return fmt.Errorf("items[%d].price_per_unit must not be negative", i)
		}
	}
	if req.CustomerName == nil || strings.TrimSpace(*req.CustomerName) == "" {
		return errors.New("customer_name is required")
	}
	// Payments may be empty or zero: the order is then recorded as unpaid
	// (receivable), like the cashier's PIUTANG option.
	for i, p := range req.Payments {
		switch p.PaymentMethod {
		case "cash", "qris", "transfer":
		default:
			return fmt.Errorf("payments[%d].payment_method must be cash, qris or transfer", i)
		}
		if p.AmountPaid < 0 || math.IsNaN(p.AmountPaid) || math.IsInf(p.AmountPaid, 0) {
			return fmt.Errorf("payments[%d].amount_paid must not be negative", i)
		}
	}
	return nil
}

// CreateDataRepairOrder creates and pays a backdated JOB-R / INV-R order.
// Requires DATA_REPAIR_ENABLED=true and the data-repair role.
func (h *OrderHandler) CreateDataRepairOrder(c fiber.Ctx) error {
	if !h.dataRepairEnabled {
		return response.Error(c, fiber.StatusForbidden, "Fitur data-repair tidak aktif", nil)
	}
	if !hasRole(c, DataRepairRole) {
		return response.Error(c, fiber.StatusForbidden, "Hanya akun data-repair yang boleh memakai fitur ini", nil)
	}
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return response.Error(c, fiber.StatusUnauthorized, "Unauthorized: User ID not found in context", nil)
	}

	var req dataRepairOrderReq
	if err := c.Bind().Body(&req); err != nil {
		return response.Error(c, fiber.StatusBadRequest, "Invalid request body", err.Error())
	}
	if err := validateDataRepairReq(&req); err != nil {
		return response.Error(c, fiber.StatusBadRequest, "Invalid request", err.Error())
	}
	txDate, err := parseWIB(req.TransactionDate)
	if err != nil {
		return response.Error(c, fiber.StatusBadRequest, "Invalid request", err.Error())
	}

	order, err := buildOrderFromReq(&req.CreateOrderReq)
	if err != nil {
		return response.Error(c, fiber.StatusBadRequest, "Invalid request", err.Error())
	}

	payments := make([]domain.PaymentItem, 0, len(req.Payments))
	for _, p := range req.Payments {
		payments = append(payments, domain.PaymentItem{PaymentMethod: p.PaymentMethod, AmountPaid: p.AmountPaid})
	}

	phone := ""
	if req.CustomerPhone != nil {
		phone = strings.TrimSpace(*req.CustomerPhone)
	}

	created, err := h.orderUsecase.CreateDataRepairOrder(c.Context(), order, userID, txDate,
		strings.TrimSpace(*req.CustomerName), phone, payments)
	if err != nil {
		if errors.Is(err, domain.ErrDataRepairOutsideWindow) {
			return response.Error(c, fiber.StatusBadRequest, "Tanggal transaksi di luar periode server mati", err.Error())
		}
		if strings.Contains(err.Error(), "Credit limit exceeded") {
			return response.Error(c, fiber.StatusBadRequest, "Batas limit piutang reseller terlampaui", err.Error())
		}
		return response.Error(c, fiber.StatusInternalServerError, "Failed to create data-repair order", err.Error())
	}

	return response.Created(c, "Data-repair order created", mapOrderToRes(created))
}

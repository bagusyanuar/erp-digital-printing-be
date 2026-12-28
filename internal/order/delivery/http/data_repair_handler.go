package http

// Temporary data-repair support for the normal ticket -> cashier -> invoice
// endpoints: the data-repair account sends transaction_date (the real time of
// the ticket or payment). Remove together with usecase/data_repair.go.

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/bagusyanuar/erp-digital-printing-be/internal/order/domain"
	"github.com/bagusyanuar/erp-digital-printing-be/pkg/response"
	"github.com/gofiber/fiber/v3"
)

// DataRepairRole is the only role allowed to send backdated transactions.
const DataRepairRole = "data-repair"

var wib = time.FixedZone("WIB", 7*60*60)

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

// errResponseWritten signals that repairDate already wrote the error response.
var errResponseWritten = errors.New("response written")

// repairDate decides whether a request goes through the data-repair flow.
// It returns a nil time for normal requests. For the data-repair account the
// feature switch must be on and transaction_date is required; other accounts
// may not send transaction_date. On errResponseWritten the handler must
// return nil (the error response is already set).
func (h *OrderHandler) repairDate(c fiber.Ctx, raw *string) (*time.Time, error) {
	given := raw != nil && strings.TrimSpace(*raw) != ""
	if !hasRole(c, DataRepairRole) {
		if given {
			return nil, writeErr(c, fiber.StatusForbidden, "transaction_date hanya untuk akun data-repair", nil)
		}
		return nil, nil
	}
	if !h.dataRepairEnabled {
		return nil, writeErr(c, fiber.StatusForbidden, "Fitur data-repair tidak aktif", nil)
	}
	if !given {
		return nil, writeErr(c, fiber.StatusBadRequest, "Tanggal & jam transaksi wajib diisi", nil)
	}
	t, err := parseWIB(*raw)
	if err != nil {
		return nil, writeErr(c, fiber.StatusBadRequest, "Invalid request", err.Error())
	}
	return &t, nil
}

func writeErr(c fiber.Ctx, status int, msg string, detail any) error {
	if err := response.Error(c, status, msg, detail); err != nil {
		return err
	}
	return errResponseWritten
}

// finishRepairDate converts repairDate's error into the handler's return value.
func finishRepairDate(err error) error {
	if errors.Is(err, errResponseWritten) {
		return nil
	}
	return err
}

// orderError maps data-repair rule violations to 400 with a readable message;
// anything else keeps the endpoint's usual 500.
func orderError(c fiber.Ctx, err error, fallback string) error {
	switch {
	case errors.Is(err, domain.ErrDataRepairOutsideWindow):
		return response.Error(c, fiber.StatusBadRequest, "Tanggal tiket harus 14-17 Des 2026", err.Error())
	case errors.Is(err, domain.ErrDataRepairInvalidPayDate):
		return response.Error(c, fiber.StatusBadRequest, "Tanggal bayar tidak boleh sebelum tanggal tiket/invoice atau melewati hari ini", err.Error())
	case errors.Is(err, domain.ErrRepairOrderNeedsRepairFlow):
		return response.Error(c, fiber.StatusBadRequest, "Tiket JOB-R hanya bisa dibayar lewat akun data-repair", err.Error())
	case errors.Is(err, domain.ErrNotRepairOrder):
		return response.Error(c, fiber.StatusBadRequest, "Akun data-repair hanya boleh memproses tiket JOB-R", err.Error())
	}
	return response.Error(c, fiber.StatusInternalServerError, fallback, err.Error())
}

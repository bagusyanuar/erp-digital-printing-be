package http

import (
	"bytes"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/bagusyanuar/erp-digital-printing-be/internal/receivable/domain"
	"github.com/bagusyanuar/erp-digital-printing-be/pkg/request"
	"github.com/bagusyanuar/erp-digital-printing-be/pkg/response"
	"github.com/gofiber/fiber/v3"
)

type ReceivableHandler struct {
	usecase domain.ReceivableUsecase
}

func NewReceivableHandler(usecase domain.ReceivableUsecase) *ReceivableHandler {
	return &ReceivableHandler{usecase: usecase}
}

func (h *ReceivableHandler) GetCustomerReceivables(c fiber.Ctx) error {
	var params request.PaginationParam
	if err := c.Bind().Query(&params); err != nil {
		return response.Error(c, fiber.StatusBadRequest, "Invalid query parameters", err.Error())
	}

	search := c.Query("search", "")
	status := c.Query("status", "ALL")
	startDateStr := c.Query("start_date", "")
	endDateStr := c.Query("end_date", "")

	var startDate, endDate *time.Time
	if startDateStr != "" && endDateStr != "" {
		t1, err1 := time.ParseInLocation("2006-01-02", startDateStr, time.Local)
		t2, err2 := time.ParseInLocation("2006-01-02", endDateStr, time.Local)
		if err1 == nil && err2 == nil {
			t1 = time.Date(t1.Year(), t1.Month(), t1.Day(), 0, 0, 0, 0, time.Local)
			t2 = time.Date(t2.Year(), t2.Month(), t2.Day(), 23, 59, 59, 999999999, time.Local)
			startDate = &t1
			endDate = &t2
		}
	}

	data, total, err := h.usecase.GetCustomerReceivables(c.Context(), params, search, status, startDate, endDate)
	if err != nil {
		return response.Error(c, fiber.StatusInternalServerError, "Failed to fetch customer receivables", err.Error())
	}

	meta := response.Meta{
		Pagination: &response.Pagination{
			TotalItems:  total,
			TotalPages:  int(math.Ceil(float64(total) / float64(params.GetLimit()))),
			CurrentPage: params.GetPage(),
			Limit:       params.GetLimit(),
		},
	}

	return response.Success(c, "Customer receivables retrieved successfully", data, meta)
}

func (h *ReceivableHandler) GetSettledInvoices(c fiber.Ctx) error {
	var params request.PaginationParam
	if err := c.Bind().Query(&params); err != nil {
		return response.Error(c, fiber.StatusBadRequest, "Invalid query parameters", err.Error())
	}

	search := c.Query("search", "")
	startDateStr := c.Query("start_date", "")
	endDateStr := c.Query("end_date", "")

	var startDate, endDate *time.Time
	if startDateStr != "" && endDateStr != "" {
		t1, err1 := time.ParseInLocation("2006-01-02", startDateStr, time.Local)
		t2, err2 := time.ParseInLocation("2006-01-02", endDateStr, time.Local)
		if err1 == nil && err2 == nil {
			t1 = time.Date(t1.Year(), t1.Month(), t1.Day(), 0, 0, 0, 0, time.Local)
			t2 = time.Date(t2.Year(), t2.Month(), t2.Day(), 23, 59, 59, 999999999, time.Local)
			startDate = &t1
			endDate = &t2
		}
	}

	data, total, err := h.usecase.GetSettledInvoices(c.Context(), params, search, startDate, endDate)
	if err != nil {
		return response.Error(c, fiber.StatusInternalServerError, "Failed to fetch settled receivables", err.Error())
	}

	meta := response.Meta{
		Pagination: &response.Pagination{
			TotalItems:  total,
			TotalPages:  int(math.Ceil(float64(total) / float64(params.GetLimit()))),
			CurrentPage: params.GetPage(),
			Limit:       params.GetLimit(),
		},
	}

	return response.Success(c, "Settled receivables retrieved successfully", data, meta)
}

func (h *ReceivableHandler) GetSummary(c fiber.Ctx) error {
	res, err := h.usecase.GetSummary(c.Context())
	if err != nil {
		return response.Error(c, fiber.StatusInternalServerError, "Failed to fetch receivable summary", err.Error())
	}

	return response.Success(c, "Receivable summary retrieved successfully", res, nil)
}

// ExportExcel mengunduh Excel piutang sesuai tab & filter yang sedang aktif di halaman.
// Query: tab=active|history, search, status (tab aktif), start_date & end_date (YYYY-MM-DD, keduanya atau tidak sama sekali).
func (h *ReceivableHandler) ExportExcel(c fiber.Ctx) error {
	filter := domain.ReceivableExportFilter{
		Tab:    domain.ExportTabActive,
		Search: c.Query("search", ""),
		Status: c.Query("status", "ALL"),
	}
	if strings.EqualFold(c.Query("tab", ""), domain.ExportTabHistory) {
		filter.Tab = domain.ExportTabHistory
	}

	startDateStr := c.Query("start_date", "")
	endDateStr := c.Query("end_date", "")
	if startDateStr != "" && endDateStr != "" {
		t1, err1 := time.ParseInLocation("2006-01-02", startDateStr, time.Local)
		t2, err2 := time.ParseInLocation("2006-01-02", endDateStr, time.Local)
		if err1 != nil || err2 != nil {
			return response.Error(c, fiber.StatusBadRequest, "Invalid date format, expected YYYY-MM-DD", nil)
		}
		t1 = time.Date(t1.Year(), t1.Month(), t1.Day(), 0, 0, 0, 0, time.Local)
		t2 = time.Date(t2.Year(), t2.Month(), t2.Day(), 23, 59, 59, 999999999, time.Local)
		filter.StartDate = &t1
		filter.EndDate = &t2
	}

	f, err := h.usecase.ExportExcel(c.Context(), filter)
	if err != nil {
		return response.Error(c, fiber.StatusInternalServerError, "Failed to export receivables", err.Error())
	}
	defer func() {
		_ = f.Close()
	}()

	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		return response.Error(c, fiber.StatusInternalServerError, "Failed to write excel to buffer", err.Error())
	}

	prefix := "Piutang_Aktif"
	if filter.Tab == domain.ExportTabHistory {
		prefix = "Piutang_Lunas"
	}
	filename := fmt.Sprintf("%s_%s.xlsx", prefix, time.Now().Format("20060102_150405"))
	if filter.StartDate != nil && filter.EndDate != nil {
		filename = fmt.Sprintf("%s_%s_%s.xlsx", prefix, filter.StartDate.Format("20060102"), filter.EndDate.Format("20060102"))
	}

	c.Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	c.Set("Content-Disposition", fmt.Sprintf("attachment; filename=%s", filename))

	return c.Send(buf.Bytes())
}

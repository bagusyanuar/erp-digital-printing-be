package http

import (
	"bytes"
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/bagusyanuar/erp-digital-printing-be/internal/expense/delivery/http/dto"
	"github.com/bagusyanuar/erp-digital-printing-be/internal/expense/domain"
	"github.com/bagusyanuar/erp-digital-printing-be/pkg/request"
	"github.com/bagusyanuar/erp-digital-printing-be/pkg/response"
	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
)

type ExpenseHandler struct {
	usecase domain.ExpenseUsecase
}

func NewExpenseHandler(usecase domain.ExpenseUsecase) *ExpenseHandler {
	return &ExpenseHandler{usecase: usecase}
}

// --- CATEGORIES ---

func (h *ExpenseHandler) CreateCategory(c fiber.Ctx) error {
	var req dto.CreateCategoryReq
	if err := c.Bind().Body(&req); err != nil {
		return response.Error(c, fiber.StatusBadRequest, "Invalid request body", err.Error())
	}

	category := &domain.ExpenseCategory{
		Name:              req.Name,
		Group:             req.Group,
		ProductCategoryID: req.ProductCategoryID,
		Sequence:          req.Sequence,
	}

	if err := h.usecase.CreateCategory(c.Context(), category); err != nil {
		return response.Error(c, fiber.StatusInternalServerError, "Failed to create expense category", err.Error())
	}

	return response.Created(c, "Expense category created successfully", category)
}

func (h *ExpenseHandler) FindAllCategories(c fiber.Ctx) error {
	group := c.Query("group", "")
	categories, err := h.usecase.FindAllCategories(c.Context(), group)
	if err != nil {
		return response.Error(c, fiber.StatusInternalServerError, "Failed to fetch expense categories", err.Error())
	}

	return response.Success(c, "Expense categories fetched successfully", categories, nil)
}

func (h *ExpenseHandler) FindCategoryByID(c fiber.Ctx) error {
	idStr := c.Params("id")
	id, err := uuid.Parse(idStr)
	if err != nil {
		return response.Error(c, fiber.StatusBadRequest, "Invalid category ID", err.Error())
	}

	category, err := h.usecase.FindCategoryByID(c.Context(), id)
	if err != nil {
		return response.Error(c, fiber.StatusNotFound, "Expense category not found", err.Error())
	}

	return response.Success(c, "Expense category fetched successfully", category, nil)
}

func (h *ExpenseHandler) UpdateCategory(c fiber.Ctx) error {
	idStr := c.Params("id")
	id, err := uuid.Parse(idStr)
	if err != nil {
		return response.Error(c, fiber.StatusBadRequest, "Invalid category ID", err.Error())
	}

	var req dto.UpdateCategoryReq
	if err := c.Bind().Body(&req); err != nil {
		return response.Error(c, fiber.StatusBadRequest, "Invalid request body", err.Error())
	}

	category, err := h.usecase.FindCategoryByID(c.Context(), id)
	if err != nil {
		return response.Error(c, fiber.StatusNotFound, "Expense category not found", err.Error())
	}

	category.Name = req.Name
	category.Group = req.Group
	category.ProductCategoryID = req.ProductCategoryID
	if req.Sequence > 0 {
		category.Sequence = req.Sequence
	}

	if err := h.usecase.UpdateCategory(c.Context(), category); err != nil {
		return response.Error(c, fiber.StatusInternalServerError, "Failed to update expense category", err.Error())
	}

	return response.Success(c, "Expense category updated successfully", category, nil)
}

func (h *ExpenseHandler) DeleteCategory(c fiber.Ctx) error {
	idStr := c.Params("id")
	id, err := uuid.Parse(idStr)
	if err != nil {
		return response.Error(c, fiber.StatusBadRequest, "Invalid category ID", err.Error())
	}

	if err := h.usecase.DeleteCategory(c.Context(), id); err != nil {
		return response.Error(c, fiber.StatusInternalServerError, "Failed to delete expense category", err.Error())
	}

	return response.Success[any](c, "Expense category deleted successfully", nil, nil)
}

func (h *ExpenseHandler) ReorderCategories(c fiber.Ctx) error {
	var req request.ReorderRequest
	if err := c.Bind().Body(&req); err != nil {
		return response.Error(c, fiber.StatusBadRequest, "Invalid request body", err.Error())
	}

	if err := h.usecase.ReorderCategories(c.Context(), req.Items); err != nil {
		return response.Error(c, fiber.StatusInternalServerError, "Failed to reorder expense categories", err.Error())
	}

	return response.Success[any](c, "Expense categories reordered successfully", nil, nil)
}

// --- EXPENSES ---

func (h *ExpenseHandler) CreateExpense(c fiber.Ctx) error {
	cashierID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return response.Error(c, fiber.StatusUnauthorized, "Unauthorized: Cashier ID not found in context", nil)
	}

	var req dto.CreateExpenseReq
	if err := c.Bind().Body(&req); err != nil {
		return response.Error(c, fiber.StatusBadRequest, "Invalid request body", err.Error())
	}

	var expenseDate time.Time
	if req.ExpenseDate != nil {
		expenseDate = *req.ExpenseDate
	} else {
		expenseDate = time.Now()
	}

	items := make([]domain.ExpenseItem, len(req.Items))
	for i, item := range req.Items {
		items[i] = domain.ExpenseItem{
			ExpenseCategoryID: item.ExpenseCategoryID,
			Description:       item.Description,
			Amount:            item.Amount,
		}
	}

	payments := make([]domain.ExpensePayment, len(req.Payments))
	for i, p := range req.Payments {
		var pDate time.Time
		if p.PaymentDate != nil {
			pDate = *p.PaymentDate
		} else {
			pDate = time.Now()
		}
		payments[i] = domain.ExpensePayment{
			Amount:        p.Amount,
			PaymentMethod: p.PaymentMethod,
			PaymentDate:   pDate,
			CashierID:     cashierID,
		}
	}

	expense := &domain.Expense{
		InvoiceNumber: req.InvoiceNumber,
		SupplierID:    req.SupplierID,
		VendorName:    req.VendorName,
		ExpenseDate:   expenseDate,
		Description:   req.Description,
		CashierID:     cashierID,
		Discount:      req.Discount,
		Items:         items,
		Payments:      payments,
	}

	if err := h.usecase.CreateExpense(c.Context(), expense); err != nil {
		return response.Error(c, fiber.StatusInternalServerError, "Failed to create expense", err.Error())
	}

	return response.Created(c, "Expense recorded successfully", expense)
}

func (h *ExpenseHandler) PayInstallment(c fiber.Ctx) error {
	cashierID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return response.Error(c, fiber.StatusUnauthorized, "Unauthorized: Cashier ID not found in context", nil)
	}

	idStr := c.Params("id")
	expenseID, err := uuid.Parse(idStr)
	if err != nil {
		return response.Error(c, fiber.StatusBadRequest, "Invalid expense ID", err.Error())
	}

	var req dto.PayInstallmentReq
	if err := c.Bind().Body(&req); err != nil {
		return response.Error(c, fiber.StatusBadRequest, "Invalid request body", err.Error())
	}

	payments := make([]domain.ExpensePayment, len(req.Payments))
	for i, p := range req.Payments {
		var pDate time.Time
		if p.PaymentDate != nil {
			pDate = *p.PaymentDate
		} else {
			pDate = time.Now()
		}
		payments[i] = domain.ExpensePayment{
			Amount:        p.Amount,
			PaymentMethod: p.PaymentMethod,
			PaymentDate:   pDate,
			CashierID:     cashierID,
		}
	}

	if err := h.usecase.PayInstallment(c.Context(), expenseID, cashierID, payments); err != nil {
		return response.Error(c, fiber.StatusInternalServerError, "Failed to record payment installment", err.Error())
	}

	return response.Success[any](c, "Payment installment recorded successfully", nil, nil)
}

func (h *ExpenseHandler) UpdatePaymentMethod(c fiber.Ctx) error {
	expenseID, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return response.Error(c, fiber.StatusBadRequest, "Invalid expense ID", err.Error())
	}

	paymentID, err := uuid.Parse(c.Params("payment_id"))
	if err != nil {
		return response.Error(c, fiber.StatusBadRequest, "Invalid payment ID", err.Error())
	}

	var req dto.UpdateExpensePaymentMethodReq
	if err := c.Bind().Body(&req); err != nil {
		return response.Error(c, fiber.StatusBadRequest, "Invalid request body", err.Error())
	}

	expense, err := h.usecase.UpdatePaymentMethod(c.Context(), expenseID, paymentID, req.PaymentMethod)
	if err != nil {
		return response.Error(c, fiber.StatusBadRequest, "Failed to update payment method", err.Error())
	}

	return response.Success(c, "Payment method updated successfully", expense, nil)
}

func (h *ExpenseHandler) FindExpenseByID(c fiber.Ctx) error {
	idStr := c.Params("id")
	id, err := uuid.Parse(idStr)
	if err != nil {
		return response.Error(c, fiber.StatusBadRequest, "Invalid expense ID", err.Error())
	}

	expense, err := h.usecase.FindExpenseByID(c.Context(), id)
	if err != nil {
		return response.Error(c, fiber.StatusNotFound, "Expense not found", err.Error())
	}

	return response.Success(c, "Expense fetched successfully", expense, nil)
}

func (h *ExpenseHandler) ExportExcel(c fiber.Ctx) error {
	var startDate, endDate *time.Time

	dateQuery := c.Query("date")
	startQuery := c.Query("start_date")
	endQuery := c.Query("end_date")

	if dateQuery != "" && startQuery == "" && endQuery == "" {
		if t, err := time.ParseInLocation("2006-01-02", dateQuery, time.Local); err == nil {
			s := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.Local)
			e := time.Date(t.Year(), t.Month(), t.Day(), 23, 59, 59, 999999999, time.Local)
			startDate = &s
			endDate = &e
		}
	} else {
		if startQuery != "" {
			if t, err := time.ParseInLocation("2006-01-02", startQuery, time.Local); err == nil {
				s := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.Local)
				startDate = &s
			}
		}
		if endQuery != "" {
			if t, err := time.ParseInLocation("2006-01-02", endQuery, time.Local); err == nil {
				e := time.Date(t.Year(), t.Month(), t.Day(), 23, 59, 59, 999999999, time.Local)
				endDate = &e
			}
		}
	}

	group := c.Query("group", "")
	categoryIDStr := c.Query("expense_category_id", "")
	var categoryID *uuid.UUID
	if categoryIDStr != "" {
		if parsed, err := uuid.Parse(categoryIDStr); err == nil {
			categoryID = &parsed
		}
	}

	productCategoryIDStr := c.Query("category_id", "")
	if productCategoryIDStr == "" {
		productCategoryIDStr = c.Query("product_category_id", "")
	}
	var productCategoryID *uuid.UUID
	if productCategoryIDStr != "" {
		if parsed, err := uuid.Parse(productCategoryIDStr); err == nil && parsed != uuid.Nil {
			productCategoryID = &parsed
		}
	}

	search := c.Query("search", "")
	status := c.Query("status", "")

	filter := domain.ExpenseFilter{
		StartDate:         startDate,
		EndDate:           endDate,
		Group:             group,
		CategoryID:        categoryID,
		ProductCategoryID: productCategoryID,
		Search:            search,
		Status:            status,
		Page:              1,
		Limit:             100000,
	}

	f, err := h.usecase.ExportExcel(c.Context(), filter)
	if err != nil {
		return response.Error(c, fiber.StatusInternalServerError, "Failed to export expense report", err.Error())
	}
	defer func() {
		_ = f.Close()
	}()

	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		return response.Error(c, fiber.StatusInternalServerError, "Failed to write excel to buffer", err.Error())
	}

	filename := fmt.Sprintf("Laporan_Pengeluaran_%s.xlsx", time.Now().Format("20060102150405"))
	if startDate != nil && endDate != nil {
		if startDate.Format("20060102") == endDate.Format("20060102") {
			filename = fmt.Sprintf("Laporan_Pengeluaran_%s.xlsx", startDate.Format("20060102"))
		} else {
			filename = fmt.Sprintf("Laporan_Pengeluaran_%s_%s.xlsx", startDate.Format("20060102"), endDate.Format("20060102"))
		}
	}

	c.Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	c.Set("Content-Disposition", fmt.Sprintf("attachment; filename=%s", filename))

	return c.Send(buf.Bytes())
}

func (h *ExpenseHandler) FindAllExpenses(c fiber.Ctx) error {
	var startDate, endDate *time.Time
	startDateStr := c.Query("start_date", "")
	endDateStr := c.Query("end_date", "")

	if startDateStr != "" {
		t, err := time.ParseInLocation("2006-01-02", startDateStr, time.Local)
		if err != nil {
			return response.Error(c, fiber.StatusBadRequest, "Invalid start_date format", err.Error())
		}
		t = time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.Local)
		startDate = &t
	}

	if endDateStr != "" {
		t, err := time.ParseInLocation("2006-01-02", endDateStr, time.Local)
		if err != nil {
			return response.Error(c, fiber.StatusBadRequest, "Invalid end_date format", err.Error())
		}
		t = time.Date(t.Year(), t.Month(), t.Day(), 23, 59, 59, 999999999, time.Local)
		endDate = &t
	}

	pageStr := c.Query("page", "1")
	page, err := strconv.Atoi(pageStr)
	if err != nil || page < 1 {
		page = 1
	}

	limitStr := c.Query("limit", "10")
	limit, err := strconv.Atoi(limitStr)
	if err != nil || limit < 1 {
		limit = 10
	}

	group := c.Query("group", "")
	categoryIDStr := c.Query("expense_category_id", "")
	var categoryID *uuid.UUID
	if categoryIDStr != "" {
		parsed, err := uuid.Parse(categoryIDStr)
		if err == nil {
			categoryID = &parsed
		}
	}

	productCategoryIDStr := c.Query("category_id", "")
	if productCategoryIDStr == "" {
		productCategoryIDStr = c.Query("product_category_id", "")
	}
	var productCategoryID *uuid.UUID
	if productCategoryIDStr != "" {
		parsed, err := uuid.Parse(productCategoryIDStr)
		if err == nil && parsed != uuid.Nil {
			productCategoryID = &parsed
		}
	}

	search := c.Query("search", "")
	status := c.Query("status", "")

	filter := domain.ExpenseFilter{
		StartDate:         startDate,
		EndDate:           endDate,
		Group:             group,
		CategoryID:        categoryID,
		ProductCategoryID: productCategoryID,
		Search:            search,
		Status:            status,
		Page:              page,
		Limit:             limit,
	}

	expenses, total, err := h.usecase.FindAllExpenses(c.Context(), filter)
	if err != nil {
		return response.Error(c, fiber.StatusInternalServerError, "Failed to fetch expenses", err.Error())
	}

	totalPages := int(math.Ceil(float64(total) / float64(limit)))

	meta := response.Meta{
		Pagination: &response.Pagination{
			TotalItems:  total,
			TotalPages:  totalPages,
			CurrentPage: page,
			Limit:       limit,
		},
	}

	return response.Success(c, "Expenses fetched successfully", expenses, meta)
}

func (h *ExpenseHandler) CancelExpense(c fiber.Ctx) error {
	cashierID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return response.Error(c, fiber.StatusUnauthorized, "Unauthorized: Cashier ID not found in context", nil)
	}

	idStr := c.Params("id")
	id, err := uuid.Parse(idStr)
	if err != nil {
		return response.Error(c, fiber.StatusBadRequest, "Invalid expense ID", err.Error())
	}

	var req dto.CancelExpenseReq
	if len(c.Body()) > 0 {
		if err := c.Bind().Body(&req); err != nil {
			return response.Error(c, fiber.StatusBadRequest, "Invalid request body", err.Error())
		}
	}

	if err := h.usecase.CancelExpense(c.Context(), id, cashierID, req.Reason); err != nil {
		return response.Error(c, fiber.StatusInternalServerError, "Failed to cancel expense", err.Error())
	}

	return response.Success[any](c, "Expense cancelled successfully", nil, nil)
}

func (h *ExpenseHandler) DeleteExpense(c fiber.Ctx) error {
	idStr := c.Params("id")
	id, err := uuid.Parse(idStr)
	if err != nil {
		return response.Error(c, fiber.StatusBadRequest, "Invalid expense ID", err.Error())
	}

	if err := h.usecase.DeleteExpense(c.Context(), id); err != nil {
		return response.Error(c, fiber.StatusInternalServerError, "Failed to delete expense", err.Error())
	}

	return response.Success[any](c, "Expense deleted successfully", nil, nil)
}

// --- ANALYTICS ---

func (h *ExpenseHandler) GetSummary(c fiber.Ctx) error {
	var startDate, endDate *time.Time
	startDateStr := c.Query("start_date", "")
	endDateStr := c.Query("end_date", "")

	if startDateStr != "" {
		t, err := time.ParseInLocation("2006-01-02", startDateStr, time.Local)
		if err != nil {
			return response.Error(c, fiber.StatusBadRequest, "Invalid start_date format", err.Error())
		}
		t = time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.Local)
		startDate = &t
	}

	if endDateStr != "" {
		t, err := time.ParseInLocation("2006-01-02", endDateStr, time.Local)
		if err != nil {
			return response.Error(c, fiber.StatusBadRequest, "Invalid end_date format", err.Error())
		}
		t = time.Date(t.Year(), t.Month(), t.Day(), 23, 59, 59, 999999999, time.Local)
		endDate = &t
	}

	summary, err := h.usecase.GetSummary(c.Context(), startDate, endDate)
	if err != nil {
		return response.Error(c, fiber.StatusInternalServerError, "Failed to fetch expense summary", err.Error())
	}

	return response.Success(c, "Expense summary fetched successfully", summary, nil)
}

func (h *ExpenseHandler) GetByProductCategory(c fiber.Ctx) error {
	var startDate, endDate *time.Time
	startDateStr := c.Query("start_date", "")
	endDateStr := c.Query("end_date", "")

	if startDateStr != "" {
		t, err := time.ParseInLocation("2006-01-02", startDateStr, time.Local)
		if err != nil {
			return response.Error(c, fiber.StatusBadRequest, "Invalid start_date format", err.Error())
		}
		t = time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.Local)
		startDate = &t
	}

	if endDateStr != "" {
		t, err := time.ParseInLocation("2006-01-02", endDateStr, time.Local)
		if err != nil {
			return response.Error(c, fiber.StatusBadRequest, "Invalid end_date format", err.Error())
		}
		t = time.Date(t.Year(), t.Month(), t.Day(), 23, 59, 59, 999999999, time.Local)
		endDate = &t
	}

	byProductCategory, err := h.usecase.GetByProductCategory(c.Context(), startDate, endDate)
	if err != nil {
		return response.Error(c, fiber.StatusInternalServerError, "Failed to fetch expense by product category", err.Error())
	}

	return response.Success(c, "Expense by product category fetched successfully", byProductCategory, nil)
}

func (h *ExpenseHandler) GetWidgets(c fiber.Ctx) error {
	var startDate, endDate *time.Time
	startDateStr := c.Query("start_date", "")
	endDateStr := c.Query("end_date", "")

	if startDateStr != "" {
		t, err := time.ParseInLocation("2006-01-02", startDateStr, time.Local)
		if err != nil {
			return response.Error(c, fiber.StatusBadRequest, "Invalid start_date format", err.Error())
		}
		t = time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.Local)
		startDate = &t
	}

	if endDateStr != "" {
		t, err := time.ParseInLocation("2006-01-02", endDateStr, time.Local)
		if err != nil {
			return response.Error(c, fiber.StatusBadRequest, "Invalid end_date format", err.Error())
		}
		t = time.Date(t.Year(), t.Month(), t.Day(), 23, 59, 59, 999999999, time.Local)
		endDate = &t
	}

	group := c.Query("group", "")
	categoryIDStr := c.Query("expense_category_id", "")
	var categoryID *uuid.UUID
	if categoryIDStr != "" {
		parsed, err := uuid.Parse(categoryIDStr)
		if err == nil {
			categoryID = &parsed
		}
	}

	productCategoryIDStr := c.Query("category_id", "")
	if productCategoryIDStr == "" {
		productCategoryIDStr = c.Query("product_category_id", "")
	}
	var productCategoryID *uuid.UUID
	if productCategoryIDStr != "" {
		parsed, err := uuid.Parse(productCategoryIDStr)
		if err == nil && parsed != uuid.Nil {
			productCategoryID = &parsed
		}
	}

	search := c.Query("search", "")
	status := c.Query("status", "")

	filter := domain.ExpenseFilter{
		StartDate:         startDate,
		EndDate:           endDate,
		Group:             group,
		CategoryID:        categoryID,
		ProductCategoryID: productCategoryID,
		Search:            search,
		Status:            status,
	}

	widgets, err := h.usecase.GetWidgets(c.Context(), filter)
	if err != nil {
		return response.Error(c, fiber.StatusInternalServerError, "Failed to fetch expense widgets", err.Error())
	}

	return response.Success(c, "Expense widgets fetched successfully", widgets, nil)
}

func (h *ExpenseHandler) GetCategoryExpenses(c fiber.Ctx) error {
	var params request.PaginationParam
	if err := c.Bind().Query(&params); err != nil {
		return response.Error(c, fiber.StatusBadRequest, "Invalid query parameters", err.Error())
	}

	search := c.Query("search", "")
	startDateStr := c.Query("start_date", "")
	endDateStr := c.Query("end_date", "")
	status := c.Query("status", "")
	group := c.Query("group", "")

	productCategoryIDStr := c.Query("category_id", "")
	if productCategoryIDStr == "" {
		productCategoryIDStr = c.Query("product_category_id", "")
	}
	var productCategoryID *uuid.UUID
	if productCategoryIDStr != "" {
		if cid, err := uuid.Parse(productCategoryIDStr); err == nil && cid != uuid.Nil {
			productCategoryID = &cid
		}
	}

	var startDate, endDate *time.Time
	if (startDateStr == "" && endDateStr != "") || (startDateStr != "" && endDateStr == "") {
		return response.Error(c, fiber.StatusBadRequest, "Invalid date range", "Both start_date and end_date must be provided together")
	}

	if startDateStr != "" && endDateStr != "" {
		t1, err1 := time.ParseInLocation("2006-01-02", startDateStr, time.Local)
		t2, err2 := time.ParseInLocation("2006-01-02", endDateStr, time.Local)
		if err1 != nil || err2 != nil {
			return response.Error(c, fiber.StatusBadRequest, "Invalid date format", "Dates must be in YYYY-MM-DD format")
		}
		t1 = time.Date(t1.Year(), t1.Month(), t1.Day(), 0, 0, 0, 0, time.Local)
		t2 = time.Date(t2.Year(), t2.Month(), t2.Day(), 23, 59, 59, 999999999, time.Local)
		startDate = &t1
		endDate = &t2
	}

	data, total, err := h.usecase.GetCategoryExpenses(c.Context(), params, search, startDate, endDate, productCategoryID, group, status)
	if err != nil {
		return response.Error(c, fiber.StatusInternalServerError, "Failed to fetch category expenses", err.Error())
	}

	res := make([]dto.CategoryExpenseItemRes, len(data))
	for i, item := range data {
		res[i] = dto.CategoryExpenseItemRes{
			ID:                  item.ID,
			CategoryID:          item.CategoryID,
			CategoryName:        item.CategoryName,
			ExpenseCategoryID:   item.ExpenseCategoryID,
			ExpenseCategoryName: item.ExpenseCategoryName,
			Description:         item.Description,
			TotalExpense:        item.TotalExpense,
			ExpenseCount:        item.ExpenseCount,
		}
	}

	limit := params.GetLimit()
	totalPages := 1
	if limit > 0 {
		totalPages = int(math.Ceil(float64(total) / float64(limit)))
	}

	meta := response.Meta{
		Pagination: &response.Pagination{
			TotalItems:  total,
			TotalPages:  totalPages,
			CurrentPage: params.GetPage(),
			Limit:       limit,
		},
	}

	return response.Success(c, "Category expenses fetched successfully", res, meta)
}

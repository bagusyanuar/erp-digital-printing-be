package repository

import (
	"context"
	"strings"
	"time"

	"github.com/bagusyanuar/erp-digital-printing-be/internal/expense/domain"
	"github.com/bagusyanuar/erp-digital-printing-be/pkg/request"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type expenseRepository struct {
	db *gorm.DB
}

func NewExpenseRepository(db *gorm.DB) domain.ExpenseRepository {
	return &expenseRepository{db: db}
}

func (r *expenseRepository) GetDB() *gorm.DB {
	return r.db
}

func (r *expenseRepository) CreateCategory(ctx context.Context, category *domain.ExpenseCategory) error {
	return r.db.WithContext(ctx).Create(category).Error
}

func (r *expenseRepository) FindCategoryByID(ctx context.Context, id uuid.UUID) (*domain.ExpenseCategory, error) {
	var category domain.ExpenseCategory
	if err := r.db.WithContext(ctx).
		Preload("ProductCategory").
		First(&category, "id = ?", id).Error; err != nil {
		return nil, err
	}
	return &category, nil
}

func (r *expenseRepository) FindAllCategories(ctx context.Context, group string) ([]domain.ExpenseCategory, error) {
	var categories []domain.ExpenseCategory
	db := r.db.WithContext(ctx).Preload("ProductCategory")
	if group != "" {
		db = db.Where(`"group" = ?`, group)
	}
	if err := db.Order("sequence ASC, created_at ASC").Find(&categories).Error; err != nil {
		return nil, err
	}
	return categories, nil
}

func (r *expenseRepository) UpdateCategory(ctx context.Context, category *domain.ExpenseCategory) error {
	return r.db.WithContext(ctx).Save(category).Error
}

func (r *expenseRepository) DeleteCategory(ctx context.Context, id uuid.UUID) error {
	return r.db.WithContext(ctx).Delete(&domain.ExpenseCategory{}, "id = ?", id).Error
}

func (r *expenseRepository) HasAssociatedExpenses(ctx context.Context, categoryID uuid.UUID) (bool, error) {
	var count int64
	if err := r.db.WithContext(ctx).Model(&domain.ExpenseItem{}).Where("expense_category_id = ?", categoryID).Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

func (r *expenseRepository) ReorderCategories(ctx context.Context, items []request.ReorderItem) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Update sequence as requested
		for _, item := range items {
			if err := tx.Model(&domain.ExpenseCategory{}).Where("id = ?", item.ID).Update("sequence", item.Sequence).Error; err != nil {
				return err
			}
		}

		// Brute-force Auto Resync
		var categories []domain.ExpenseCategory
		if err := tx.Order("sequence ASC, created_at DESC").Find(&categories).Error; err != nil {
			return err
		}

		for i, c := range categories {
			if err := tx.Model(&domain.ExpenseCategory{}).Where("id = ?", c.ID).Update("sequence", i+1).Error; err != nil {
				return err
			}
		}

		return nil
	})
}

func (r *expenseRepository) CreateExpenseTx(ctx context.Context, tx *gorm.DB, expense *domain.Expense) error {
	return tx.WithContext(ctx).Create(expense).Error
}

func (r *expenseRepository) CreateExpenseItemsTx(ctx context.Context, tx *gorm.DB, items []domain.ExpenseItem) error {
	return tx.WithContext(ctx).Create(&items).Error
}

func (r *expenseRepository) CreateExpensePaymentTx(ctx context.Context, tx *gorm.DB, payment *domain.ExpensePayment) error {
	return tx.WithContext(ctx).Create(payment).Error
}

func (r *expenseRepository) FindPaymentByID(ctx context.Context, tx *gorm.DB, paymentID uuid.UUID) (*domain.ExpensePayment, error) {
	var payment domain.ExpensePayment
	if err := tx.WithContext(ctx).First(&payment, "id = ?", paymentID).Error; err != nil {
		return nil, err
	}
	return &payment, nil
}

func (r *expenseRepository) UpdatePayment(ctx context.Context, tx *gorm.DB, payment *domain.ExpensePayment) error {
	return tx.WithContext(ctx).Model(&domain.ExpensePayment{}).
		Where("id = ?", payment.ID).
		Update("payment_method", payment.PaymentMethod).Error
}

func (r *expenseRepository) UpdateExpenseStatusTx(ctx context.Context, tx *gorm.DB, id uuid.UUID, status string) error {
	return tx.WithContext(ctx).Model(&domain.Expense{}).Where("id = ?", id).Update("status", status).Error
}

func (r *expenseRepository) CancelExpenseTx(ctx context.Context, tx *gorm.DB, id uuid.UUID, status string, description *string) error {
	updates := map[string]any{"status": status}
	if description != nil {
		updates["description"] = *description
	}
	return tx.WithContext(ctx).Model(&domain.Expense{}).Where("id = ?", id).Updates(updates).Error
}

func (r *expenseRepository) FindExpenseByID(ctx context.Context, id uuid.UUID) (*domain.Expense, error) {
	var expense domain.Expense
	if err := r.db.WithContext(ctx).
		Preload("Supplier").
		Preload("Items.ExpenseCategory.ProductCategory").
		Preload("Payments").
		First(&expense, "id = ?", id).Error; err != nil {
		return nil, err
	}
	processDiscount(&expense)
	return &expense, nil
}

func (r *expenseRepository) FindExpenseByIDTx(ctx context.Context, tx *gorm.DB, id uuid.UUID) (*domain.Expense, error) {
	var expense domain.Expense
	if err := tx.WithContext(ctx).
		Clauses(clause.Locking{Strength: "UPDATE"}).
		Preload("Supplier").
		Preload("Items.ExpenseCategory.ProductCategory").
		Preload("Payments").
		First(&expense, "id = ?", id).Error; err != nil {
		return nil, err
	}
	processDiscount(&expense)
	return &expense, nil
}

func (r *expenseRepository) FindAllExpenses(ctx context.Context, filter domain.ExpenseFilter) ([]domain.Expense, int64, error) {
	var expenses []domain.Expense
	var total int64

	db := r.db.WithContext(ctx).Model(&domain.Expense{}).
		Preload("Supplier").
		Preload("Items.ExpenseCategory.ProductCategory").
		Preload("Payments")

	if filter.Search != "" {
		db = db.Where("expense_number ILIKE ? OR vendor_name ILIKE ? OR invoice_number ILIKE ?", "%"+filter.Search+"%", "%"+filter.Search+"%", "%"+filter.Search+"%")
	}
	if filter.Status != "" {
		statuses := strings.Split(filter.Status, ",")
		db = db.Where("status IN ?", statuses)
	}
	if filter.StartDate != nil {
		db = db.Where("expense_date >= ?", *filter.StartDate)
	}
	if filter.EndDate != nil {
		db = db.Where("expense_date <= ?", *filter.EndDate)
	}
	if filter.CategoryID != nil {
		// Filter expenses where at least one item belongs to the category
		db = db.Where("id IN (SELECT expense_id FROM expense_items WHERE expense_category_id = ? AND deleted_at IS NULL)", *filter.CategoryID)
	}
	if filter.ProductCategoryID != nil {
		// Filter expenses where at least one item belongs to the specified product category
		db = db.Where("id IN (SELECT ei.expense_id FROM expense_items ei JOIN expense_categories ec ON ei.expense_category_id = ec.id WHERE ec.product_category_id = ? AND ei.deleted_at IS NULL AND ec.deleted_at IS NULL)", *filter.ProductCategoryID)
	}
	if filter.Group != "" {
		// Filter expenses where at least one item belongs to a category with the specified group
		db = db.Where("id IN (SELECT ei.expense_id FROM expense_items ei JOIN expense_categories ec ON ei.expense_category_id = ec.id WHERE ec.group = ? AND ei.deleted_at IS NULL AND ec.deleted_at IS NULL)", filter.Group)
	}

	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	offset := 0
	if filter.Page > 1 {
		offset = (filter.Page - 1) * filter.Limit
	}
	limit := 10
	if filter.Limit > 0 {
		limit = filter.Limit
	}

	if err := db.Order("expense_date desc").
		Limit(limit).
		Offset(offset).
		Find(&expenses).Error; err != nil {
		return nil, 0, err
	}

	for i := range expenses {
		processDiscount(&expenses[i])
	}

	return expenses, total, nil
}

func (r *expenseRepository) DeleteExpenseTx(ctx context.Context, tx *gorm.DB, id uuid.UUID) error {
	return tx.WithContext(ctx).Delete(&domain.Expense{}, "id = ?", id).Error
}

func (r *expenseRepository) GetSummary(ctx context.Context, startDate *time.Time, endDate *time.Time) (*domain.ExpenseSummaryRes, error) {
	var summary domain.ExpenseSummaryRes

	queryProd := r.db.WithContext(ctx).Model(&domain.ExpenseItem{}).
		Joins("JOIN expenses ON expense_items.expense_id = expenses.id").
		Joins("JOIN expense_categories ON expense_items.expense_category_id = expense_categories.id").
		Where("expense_categories.group = ?", domain.GroupProduction).
		Where("expenses.status != ?", domain.StatusCancelled).
		Where("expenses.deleted_at IS NULL").
		Where("expense_items.deleted_at IS NULL")

	queryOps := r.db.WithContext(ctx).Model(&domain.ExpenseItem{}).
		Joins("JOIN expenses ON expense_items.expense_id = expenses.id").
		Joins("JOIN expense_categories ON expense_items.expense_category_id = expense_categories.id").
		Where("expense_categories.group = ?", domain.GroupOperational).
		Where("expenses.status != ?", domain.StatusCancelled).
		Where("expenses.deleted_at IS NULL").
		Where("expense_items.deleted_at IS NULL")

	if startDate != nil {
		queryProd = queryProd.Where("expenses.expense_date >= ?", *startDate)
		queryOps = queryOps.Where("expenses.expense_date >= ?", *startDate)
	}
	if endDate != nil {
		queryProd = queryProd.Where("expenses.expense_date <= ?", *endDate)
		queryOps = queryOps.Where("expenses.expense_date <= ?", *endDate)
	}

	var totalProd, totalOps float64
	queryProd.Select("COALESCE(SUM(expense_items.amount), 0)").Row().Scan(&totalProd)
	queryOps.Select("COALESCE(SUM(expense_items.amount), 0)").Row().Scan(&totalOps)

	summary.TotalProduction = totalProd
	summary.TotalOperational = totalOps
	summary.TotalExpense = totalProd + totalOps

	return &summary, nil
}

func (r *expenseRepository) GetByProductCategory(ctx context.Context, startDate *time.Time, endDate *time.Time) ([]domain.ExpenseByProductCategoryRes, error) {
	var results []domain.ExpenseByProductCategoryRes

	db := r.db.WithContext(ctx).Model(&domain.ExpenseItem{}).
		Select("expense_categories.product_category_id, categories.name as product_category_name, COALESCE(SUM(expense_items.amount), 0) as total_amount").
		Joins("JOIN expenses ON expense_items.expense_id = expenses.id").
		Joins("JOIN expense_categories ON expense_items.expense_category_id = expense_categories.id").
		Joins("JOIN categories ON expense_categories.product_category_id = categories.id").
		Where("expense_categories.group = ?", domain.GroupProduction).
		Where("expenses.status != ?", domain.StatusCancelled).
		Where("expenses.deleted_at IS NULL").
		Where("expense_items.deleted_at IS NULL").
		Group("expense_categories.product_category_id, categories.name")

	if startDate != nil {
		db = db.Where("expenses.expense_date >= ?", *startDate)
	}
	if endDate != nil {
		db = db.Where("expenses.expense_date <= ?", *endDate)
	}

	if err := db.Scan(&results).Error; err != nil {
		return nil, err
	}

	return results, nil
}

func (r *expenseRepository) GetWidgets(ctx context.Context, filter domain.ExpenseFilter) (*domain.ExpenseWidgetsRes, error) {
	var widgets domain.ExpenseWidgetsRes

	// 1. Calculate remaining debt (Sisa Hutang Aktual - tidak terpengaruh filter)
	var remainingDebt float64
	err := r.db.WithContext(ctx).Raw(`
		SELECT COALESCE(SUM(e.amount - COALESCE(p.paid, 0)), 0)
		FROM expenses e
		LEFT JOIN (
			SELECT expense_id, SUM(amount) as paid
			FROM expense_payments
			WHERE deleted_at IS NULL
			GROUP BY expense_id
		) p ON e.id = p.expense_id
		WHERE e.deleted_at IS NULL
		  AND e.status != 'CANCELLED'
	`).Scan(&remainingDebt).Error
	if err != nil {
		return nil, err
	}
	widgets.RemainingDebt = remainingDebt

	// 2. Query total_expense and transaction_volume with filters
	itemQuery := r.db.WithContext(ctx).Table("expense_items ei").
		Joins("JOIN expenses e ON e.id = ei.expense_id AND e.deleted_at IS NULL AND e.status != ?", domain.StatusCancelled).
		Joins("JOIN expense_categories ec ON ec.id = ei.expense_category_id AND ec.deleted_at IS NULL").
		Where("ei.deleted_at IS NULL").
		Where("ec.id != '00000000-0000-0000-0000-000000000000'")

	if filter.Search != "" {
		itemQuery = itemQuery.Where("(e.expense_number ILIKE ? OR e.vendor_name ILIKE ? OR e.invoice_number ILIKE ? OR ec.name ILIKE ? OR ei.description ILIKE ?)", "%"+filter.Search+"%", "%"+filter.Search+"%", "%"+filter.Search+"%", "%"+filter.Search+"%", "%"+filter.Search+"%")
	}
	if filter.Status != "" {
		statuses := strings.Split(filter.Status, ",")
		var cleaned []string
		for _, s := range statuses {
			if trimmed := strings.TrimSpace(s); trimmed != "" {
				cleaned = append(cleaned, trimmed)
			}
		}
		if len(cleaned) > 0 {
			itemQuery = itemQuery.Where("e.status IN ?", cleaned)
		}
	}
	if filter.StartDate != nil {
		itemQuery = itemQuery.Where("e.expense_date >= ?", *filter.StartDate)
	}
	if filter.EndDate != nil {
		itemQuery = itemQuery.Where("e.expense_date <= ?", *filter.EndDate)
	}
	if filter.CategoryID != nil {
		itemQuery = itemQuery.Where("ei.expense_category_id = ?", *filter.CategoryID)
	}
	if filter.ProductCategoryID != nil {
		itemQuery = itemQuery.Where("ec.product_category_id = ?", *filter.ProductCategoryID)
	}
	if filter.Group != "" && filter.Group != "ALL" {
		itemQuery = itemQuery.Where("ec.group = ?", filter.Group)
	}

	type widgetStats struct {
		TotalExpense      float64 `gorm:"column:total_expense"`
		TransactionVolume int64   `gorm:"column:transaction_volume"`
	}
	var stats widgetStats
	err = itemQuery.Select("COALESCE(SUM(ei.amount), 0) AS total_expense, COUNT(DISTINCT e.id) AS transaction_volume").Scan(&stats).Error
	if err != nil {
		return nil, err
	}

	widgets.TotalExpense = stats.TotalExpense
	widgets.TransactionVolume = stats.TransactionVolume

	return &widgets, nil
}

func (r *expenseRepository) GetCategoryExpenses(
	ctx context.Context,
	params request.PaginationParam,
	search string,
	startDate *time.Time,
	endDate *time.Time,
	productCategoryID *uuid.UUID,
	group string,
	status string,
) ([]domain.CategoryExpenseItem, int64, error) {
	targetGroup := domain.GroupProduction
	if group != "" {
		targetGroup = group
	}

	query := r.db.WithContext(ctx).Table("expense_items ei").
		Joins("JOIN expenses e ON e.id = ei.expense_id AND e.deleted_at IS NULL AND e.status != ?", domain.StatusCancelled).
		Joins("JOIN expense_categories ec ON ec.id = ei.expense_category_id AND ec.deleted_at IS NULL").
		Joins("JOIN categories c ON c.id = ec.product_category_id AND c.deleted_at IS NULL").
		Where("ei.deleted_at IS NULL").
		Where("ec.group = ?", targetGroup).
		Where("ec.product_category_id IS NOT NULL").
		Where("ec.id != '00000000-0000-0000-0000-000000000000'")

	if startDate != nil {
		query = query.Where("e.expense_date >= ?", *startDate)
	}
	if endDate != nil {
		query = query.Where("e.expense_date <= ?", *endDate)
	}

	if status != "" {
		statuses := strings.Split(status, ",")
		var cleaned []string
		for _, s := range statuses {
			if trimmed := strings.TrimSpace(s); trimmed != "" {
				cleaned = append(cleaned, trimmed)
			}
		}
		if len(cleaned) > 0 {
			query = query.Where("e.status IN ?", cleaned)
		}
	}

	if productCategoryID != nil && *productCategoryID != uuid.Nil {
		query = query.Where("ec.product_category_id = ?", *productCategoryID)
	}

	if search != "" {
		searchText := "%" + search + "%"
		query = query.Where("(ec.name ILIKE ? OR ei.description ILIKE ? OR c.name ILIKE ?)", searchText, searchText, searchText)
	}

	groupQuery := query.Session(&gorm.Session{}).
		Select(`
			ec.id AS id,
			ec.id AS expense_category_id,
			ec.name AS expense_category_name,
			c.id AS category_id,
			c.name AS category_name,
			COALESCE(MAX(NULLIF(ei.description, '')), '') AS description,
			COALESCE(SUM(ei.amount), 0) AS total_expense,
			COUNT(DISTINCT e.id) AS expense_count
		`).
		Group("ec.id, ec.name, c.id, c.name")

	var total int64
	countQuery := groupQuery.Session(&gorm.Session{})
	if err := r.db.WithContext(ctx).Table("(?) AS grouped_records", countQuery).Count(&total).Error; err != nil {
		return nil, 0, err
	}

	orderClause := "total_expense DESC"
	if params.SortBy != "" {
		orderClause = params.GetSort()
	}

	queryExec := groupQuery.Session(&gorm.Session{}).Order(orderClause)
	if params.Limit != -1 {
		queryExec = queryExec.Limit(params.GetLimit()).Offset(params.GetOffset())
	}

	var results []domain.CategoryExpenseItem
	if err := queryExec.Scan(&results).Error; err != nil {
		return nil, 0, err
	}

	return results, total, nil
}

func processDiscount(expense *domain.Expense) {
	var filteredItems []domain.ExpenseItem
	for _, item := range expense.Items {
		if item.ExpenseCategoryID.String() == "00000000-0000-0000-0000-000000000000" {
			expense.Discount += item.Amount
		} else {
			filteredItems = append(filteredItems, item)
		}
	}
	expense.Items = filteredItems
}

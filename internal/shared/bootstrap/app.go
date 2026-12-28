package bootstrap

import (
	"context"
	"fmt"
	"time"

	"github.com/bagusyanuar/erp-digital-printing-be/internal/shared/config"
	"github.com/bagusyanuar/erp-digital-printing-be/internal/shared/database"
	"github.com/bagusyanuar/erp-digital-printing-be/internal/shared/logger"
	"github.com/bagusyanuar/erp-digital-printing-be/internal/shared/container"
	"github.com/bagusyanuar/erp-digital-printing-be/internal/shared/middleware"
	"github.com/bagusyanuar/erp-digital-printing-be/pkg/response"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/cors"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type App struct {
	Config    *config.Config
	Logger    *zap.Logger
	DB        *gorm.DB
	Fiber     *fiber.App
	Container *container.Container
}

func NewApp() (*App, error) {
	// 1. Load Config
	cfg, err := config.LoadConfig()
	if err != nil {
		return nil, fmt.Errorf("failed to load config: %w", err)
	}

	// 2. Initialize Logger
	zapLogger, err := logger.NewLogger(cfg)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize logger: %w", err)
	}

	// 3. Initialize Database
	db, err := database.NewDatabase(cfg)
	if err != nil {
		zapLogger.Sync()
		return nil, fmt.Errorf("failed to connect to database: %w", err)
	}

	zapLogger.Info("Database connection established")

	// 4. Initialize Container
	ctn := container.NewContainer(db, cfg, zapLogger)

	// 5. Initialize Fiber
	fiberApp := fiber.New(fiber.Config{
		AppName:      cfg.App.Name,
		ErrorHandler: NewGlobalErrorHandler(zapLogger),
	})

	return &App{
		Config:    cfg,
		Logger:    zapLogger,
		DB:        db,
		Fiber:     fiberApp,
		Container: ctn,
	}, nil
}

func (a *App) SetupRoutes() {
	// 1. CORS Middleware
	a.Fiber.Use(cors.New(cors.Config{
		AllowOrigins:     a.Config.App.AllowedOrigins,
		AllowHeaders:     []string{"Origin", "Content-Type", "Accept", "Authorization"},
		ExposeHeaders:    []string{"Content-Disposition"},
		AllowMethods:     []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
		AllowCredentials: true,
	}))

	a.Fiber.Get("/health", func(c fiber.Ctx) error {
		return response.Success(c, "Service is healthy", fiber.Map{
			"status":  "ok",
			"version": a.Config.App.Version,
		}, nil)
	})

	// API Group
	api := a.Fiber.Group("/api")
	v1 := api.Group("/v1")

	// Auth Routes (Public)
	authRoutes := v1.Group("/auth")
	authRoutes.Post("/login", a.Container.AuthHandler.Login)
	authRoutes.Post("/refresh", a.Container.AuthHandler.RefreshToken)
	authRoutes.Post("/logout", a.Container.AuthHandler.Logout)

	// Protected Routes (Auth + RBAC)
	protected := v1.Group("/", middleware.AuthMiddleware(a.Container.JWTUtil), middleware.RBACMiddleware(a.Container.Casbin))

	// Get Current Profile
	protected.Get("/me", a.Container.UserHandler.GetMe)

	// User Routes
	userRoutes := protected.Group("/users")
	userRoutes.Post("/", a.Container.UserHandler.Create)
	userRoutes.Get("/", a.Container.UserHandler.FindAll)
	userRoutes.Get("/:id", a.Container.UserHandler.FindByID)
	userRoutes.Put("/:id", a.Container.UserHandler.Update)
	userRoutes.Put("/:id/password", a.Container.UserHandler.ChangePassword)
	userRoutes.Delete("/:id", a.Container.UserHandler.Delete)

	// RBAC Management Routes
	rbacRoutes := protected.Group("/rbac")
	rbacRoutes.Post("/roles", a.Container.RBACHandler.CreateRole)
	rbacRoutes.Get("/roles", a.Container.RBACHandler.FindAllRoles)
	rbacRoutes.Delete("/roles/:id", a.Container.RBACHandler.DeleteRole)
	rbacRoutes.Post("/assign-role", a.Container.RBACHandler.AssignRoleToUser)

	// Reseller Routes
	resellerRoutes := protected.Group("/resellers")
	resellerRoutes.Post("/", a.Container.ResellerHandler.Create)
	resellerRoutes.Get("/", a.Container.ResellerHandler.FindAll)
	resellerRoutes.Get("/:id", a.Container.ResellerHandler.FindByID)
	resellerRoutes.Put("/:id", a.Container.ResellerHandler.Update)
	resellerRoutes.Delete("/:id", a.Container.ResellerHandler.Delete)

	// Category Routes
	categoryRoutes := protected.Group("/categories")
	categoryRoutes.Post("/", a.Container.CategoryHandler.Create)
	categoryRoutes.Get("/", a.Container.CategoryHandler.FindAll)
	categoryRoutes.Put("/reorder", a.Container.CategoryHandler.Reorder)
	categoryRoutes.Get("/:id", a.Container.CategoryHandler.FindByID)
	categoryRoutes.Put("/:id", a.Container.CategoryHandler.Update)
	categoryRoutes.Patch("/:id/spk-category", a.Container.CategoryHandler.AssignSPKCategory)
	categoryRoutes.Delete("/:id", a.Container.CategoryHandler.Delete)

	// Attribute Routes
	attributeRoutes := protected.Group("/attributes")
	attributeRoutes.Post("/", a.Container.AttributeHandler.Create)
	attributeRoutes.Get("/", a.Container.AttributeHandler.FindAll)
	attributeRoutes.Get("/:id", a.Container.AttributeHandler.FindByID)
	attributeRoutes.Put("/:id", a.Container.AttributeHandler.Update)
	attributeRoutes.Delete("/:id", a.Container.AttributeHandler.Delete)

	// Product & Variant Routes
	productRoutes := protected.Group("/products")
	productRoutes.Post("/", a.Container.ProductHandler.Create)
	productRoutes.Get("/", a.Container.ProductHandler.FindAll)
	productRoutes.Get("/check-price", a.Container.ProductHandler.CheckPrice)
	productRoutes.Put("/reorder", a.Container.ProductHandler.Reorder)
	productRoutes.Get("/:id", a.Container.ProductHandler.FindByID)
	productRoutes.Put("/:id", a.Container.ProductHandler.Update)
	productRoutes.Delete("/:id", a.Container.ProductHandler.Delete)
	productRoutes.Post("/:product_id/variants", a.Container.ProductHandler.CreateVariant)

	// Order & Job Entry Routes
	orderRoutes := protected.Group("/orders")
	orderRoutes.Post("/draft", a.Container.OrderHandler.SaveDraft)
	orderRoutes.Put("/:id", a.Container.OrderHandler.UpdateDraft)
	orderRoutes.Post("/submit", a.Container.OrderHandler.SubmitToCashier)
	// Temporary: backdated re-entry of outage transactions (DATA_REPAIR_ENABLED + data-repair role)
	orderRoutes.Post("/data-repair", a.Container.OrderHandler.CreateDataRepairOrder)
	orderRoutes.Put("/:id/submit", a.Container.OrderHandler.SubmitExistingToCashier)
	orderRoutes.Post("/:id/pay", a.Container.OrderHandler.ProcessPayment)
	orderRoutes.Post("/:id/repay", a.Container.OrderHandler.Repay)
	orderRoutes.Post("/:id/refund", a.Container.OrderHandler.Refund)
	orderRoutes.Post("/:id/cancel", a.Container.OrderHandler.CancelOrder)
	orderRoutes.Post("/:id/merge", a.Container.OrderHandler.MergeOrder)
	orderRoutes.Get("/reports/widgets", a.Container.OrderHandler.GetReportsWidgets)
	orderRoutes.Get("/reports/sales-widgets", a.Container.OrderHandler.GetSalesReportWidgets)
	orderRoutes.Get("/reports/sales-trend", a.Container.OrderHandler.GetSalesTrend)
	orderRoutes.Get("/reports/category-sales", a.Container.OrderHandler.GetCategorySales)
	orderRoutes.Get("/reports/product-sales", a.Container.OrderHandler.GetProductSales)
	orderRoutes.Get("/reports/payment-sales", a.Container.OrderHandler.GetPaymentMethodSales)
	orderRoutes.Get("/", a.Container.OrderHandler.FindAll)
	orderRoutes.Get("/:id", a.Container.OrderHandler.FindByID)
	orderRoutes.Get("/:id/payments", a.Container.OrderHandler.GetPaymentsByOrderID)
	orderRoutes.Patch("/:id/payments/:payment_id", a.Container.OrderHandler.UpdatePaymentMethod)
	orderRoutes.Put("/:id/payments/:payment_id", a.Container.OrderHandler.UpdatePaymentMethod)
	orderRoutes.Get("/:id/spk", a.Container.OrderHandler.GetSPKByID)
	orderRoutes.Patch("/:id/status", a.Container.OrderHandler.UpdateStatus)

	// Receivable Routes
	receivableRoutes := protected.Group("/customer-receivables")
	receivableRoutes.Get("/", a.Container.ReceivableHandler.GetCustomerReceivables)
	receivableRoutes.Get("/settled", a.Container.ReceivableHandler.GetSettledInvoices)
	receivableRoutes.Get("/summary", a.Container.ReceivableHandler.GetSummary)

	// Payable Routes
	payableRoutes := protected.Group("/vendor-payables")
	payableRoutes.Get("/", a.Container.PayableHandler.GetVendorPayables)
	payableRoutes.Get("/settled", a.Container.PayableHandler.GetSettledPayables)
	payableRoutes.Get("/summary", a.Container.PayableHandler.GetSummary)

	// Cash Flow Routes
	cashFlowRoutes := protected.Group("/reports/cash-flow")
	cashFlowRoutes.Get("/", a.Container.CashFlowHandler.GetReport)
	cashFlowRoutes.Get("/export", a.Container.CashFlowHandler.ExportExcel)
	cashFlowRoutes.Get("/summary", a.Container.CashFlowHandler.GetSummary)
	cashFlowRoutes.Post("/adjustment", a.Container.CashFlowHandler.CreateAdjustment)
	cashFlowRoutes.Get("/accounts", a.Container.CashFlowHandler.FindAllAccounts)
	cashFlowRoutes.Post("/transfers", a.Container.CashFlowHandler.CreateFundTransfer)
	cashFlowRoutes.Get("/transfers", a.Container.CashFlowHandler.GetFundTransfers)
	cashFlowRoutes.Get("/transfers/widgets", a.Container.CashFlowHandler.GetFundTransferWidgets)
	cashFlowRoutes.Delete("/transfers/:id", a.Container.CashFlowHandler.CancelFundTransfer)

	// Finishing Routes
	finishingRoutes := protected.Group("/finishings")
	finishingRoutes.Post("/", a.Container.OrderHandler.CreateFinishing)
	finishingRoutes.Get("/", a.Container.OrderHandler.FindAllFinishings)

	// Expense Categories Routes
	expenseCategoryRoutes := protected.Group("/expense-categories")
	expenseCategoryRoutes.Post("/", a.Container.ExpenseHandler.CreateCategory)
	expenseCategoryRoutes.Get("/", a.Container.ExpenseHandler.FindAllCategories)
	expenseCategoryRoutes.Put("/reorder", a.Container.ExpenseHandler.ReorderCategories)
	expenseCategoryRoutes.Get("/:id", a.Container.ExpenseHandler.FindCategoryByID)
	expenseCategoryRoutes.Put("/:id", a.Container.ExpenseHandler.UpdateCategory)
	expenseCategoryRoutes.Delete("/:id", a.Container.ExpenseHandler.DeleteCategory)

	// Expenses Routes
	expenseRoutes := protected.Group("/expenses")
	expenseRoutes.Post("/", a.Container.ExpenseHandler.CreateExpense)
	expenseRoutes.Get("/export", a.Container.ExpenseHandler.ExportExcel)
	expenseRoutes.Get("/reports/widgets", a.Container.ExpenseHandler.GetWidgets)
	expenseRoutes.Get("/reports/category-expenses", a.Container.ExpenseHandler.GetCategoryExpenses)
	expenseRoutes.Get("/", a.Container.ExpenseHandler.FindAllExpenses)
	expenseRoutes.Get("/:id", a.Container.ExpenseHandler.FindExpenseByID)
	expenseRoutes.Post("/:id/payments", a.Container.ExpenseHandler.PayInstallment)
	expenseRoutes.Patch("/:id/payments/:payment_id", a.Container.ExpenseHandler.UpdatePaymentMethod)
	expenseRoutes.Put("/:id/payments/:payment_id", a.Container.ExpenseHandler.UpdatePaymentMethod)
	expenseRoutes.Post("/:id/pay", a.Container.PayableHandler.PayExpense)
	expenseRoutes.Post("/:id/cancel", a.Container.ExpenseHandler.CancelExpense)
	expenseRoutes.Delete("/:id", a.Container.ExpenseHandler.DeleteExpense)

	// Expenses Analytics Routes
	expenseAnalyticsRoutes := protected.Group("/expenses/analytics")
	expenseAnalyticsRoutes.Get("/summary", a.Container.ExpenseHandler.GetSummary)
	expenseAnalyticsRoutes.Get("/by-product-category", a.Container.ExpenseHandler.GetByProductCategory)

	// Supplier Routes
	supplierRoutes := protected.Group("/suppliers")
	supplierRoutes.Post("/", a.Container.SupplierHandler.Create)
	supplierRoutes.Get("/", a.Container.SupplierHandler.FindAll)
	supplierRoutes.Put("/reorder", a.Container.SupplierHandler.Reorder)
	supplierRoutes.Get("/:id", a.Container.SupplierHandler.FindByID)
	supplierRoutes.Put("/:id", a.Container.SupplierHandler.Update)
	supplierRoutes.Delete("/:id", a.Container.SupplierHandler.Delete)

	// Capital Routes
	capitalRoutes := protected.Group("/capital")
	capitalRoutes.Post("/", a.Container.CapitalHandler.Create)
	capitalRoutes.Get("/", a.Container.CapitalHandler.FindAll)
	capitalRoutes.Delete("/:id", a.Container.CapitalHandler.Delete)

	// Report Routes
	reportRoutes := protected.Group("/reports")
	reportRoutes.Get("/sales/export", a.Container.ReportHandler.ExportSalesReport)
	reportRoutes.Get("/expenses/export", a.Container.ExpenseHandler.ExportExcel)
	reportRoutes.Get("/profit-loss", a.Container.ReportHandler.GetProfitLoss)
	reportRoutes.Get("/profit-loss/export", a.Container.ReportHandler.ExportProfitLoss)
	reportRoutes.Get("/profit-loss/trend", a.Container.ReportHandler.GetProfitLossTrend)

	// Dashboard Routes
	dashboardRoutes := protected.Group("/dashboard")
	dashboardRoutes.Get("/widgets", a.Container.DashboardHandler.GetWidgets)
	dashboardRoutes.Get("/weekly-revenue", a.Container.DashboardHandler.GetWeeklyRevenue)
}

func (a *App) Start() error {
	a.SetupRoutes()

	listenAddr := fmt.Sprintf(":%d", a.Config.App.Port)
	a.Logger.Info("Starting server",
		zap.String("app", a.Config.App.Name),
		zap.String("addr", listenAddr),
		zap.String("env", a.Config.App.Env),
	)

	return a.Fiber.Listen(listenAddr)
}

func (a *App) Shutdown() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// 1. Shutdown Fiber
	if err := a.Fiber.ShutdownWithContext(ctx); err != nil {
		a.Logger.Error("Error shutting down Fiber", zap.Error(err))
	}

	// 2. Close DB Connection
	sqlDB, err := a.DB.DB()
	if err == nil {
		if err := sqlDB.Close(); err != nil {
			a.Logger.Error("Error closing database connection", zap.Error(err))
		}
	}

	// 3. Sync Logger
	a.Logger.Info("Server shutdown complete")
	a.Logger.Sync()
}

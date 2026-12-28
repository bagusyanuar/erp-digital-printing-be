package domain

import (
	"context"
	"errors"
	"time"

	productDomain "github.com/bagusyanuar/erp-digital-printing-be/internal/product/domain"
	resellerDomain "github.com/bagusyanuar/erp-digital-printing-be/internal/reseller/domain"
	userDomain "github.com/bagusyanuar/erp-digital-printing-be/internal/user/domain"
	"github.com/bagusyanuar/erp-digital-printing-be/pkg/request"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Order Status Constants
const (
	StatusDraft          = "DRAFT"
	StatusPendingPayment = "PENDING_PAYMENT"
	StatusInProduction   = "IN_PRODUCTION"
	StatusReadyForPickup = "READY_FOR_PICKUP"
	StatusCompleted      = "COMPLETED"
	StatusCancelled      = "CANCELLED"
	StatusRefund         = "REFUND"
)

// Document number prefixes. The "-R" variants mark orders re-entered through
// the temporary data-repair flow (transactions recorded elsewhere while the
// server was down); they use their own sequences.
const (
	JobPrefix       = "JOB"
	JobPrefixRepair = "JOB-R"
	InvPrefix       = "INV"
	InvPrefixRepair = "INV-R"
)

// Data-repair (temporary) errors.
var (
	// ErrDataRepairOutsideWindow: ticket date outside the outage window.
	ErrDataRepairOutsideWindow = errors.New("transaction date is outside the data-repair window")
	// ErrDataRepairInvalidPayDate: payment date before the ticket/invoice or in the future.
	ErrDataRepairInvalidPayDate = errors.New("payment date must be between the ticket date and now")
	// ErrRepairOrderNeedsRepairFlow: a JOB-R ticket paid through the normal cashier.
	ErrRepairOrderNeedsRepairFlow = errors.New("JOB-R ticket can only be paid by the data-repair account")
	// ErrNotRepairOrder: the data-repair account paying a normal order.
	ErrNotRepairOrder = errors.New("the data-repair account can only pay JOB-R tickets")
)

// Payment Status Constants
const (
	PaymentStatusUnpaid      = "UNPAID"
	PaymentStatusPartialPaid = "PARTIAL_PAID"
	PaymentStatusPaid        = "PAID"
)

// Finishing model
type Finishing struct {
	ID        uuid.UUID      `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	Name      string         `gorm:"type:varchar(255);not null" json:"name"`
	Price     float64        `gorm:"type:decimal(15,2);not null;default:0" json:"price"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `gorm:"index" json:"deleted_at,omitempty"`
}

func (f *Finishing) BeforeCreate(tx *gorm.DB) error {
	if f.ID == uuid.Nil {
		f.ID = uuid.New()
	}
	return nil
}

// Order model
type Order struct {
	ID                   uuid.UUID                `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	JobNumber            string                   `gorm:"type:varchar(100);unique;not null" json:"job_number"`
	InvoiceNumber        *string                  `gorm:"type:varchar(100);unique" json:"invoice_number,omitempty"`
	ResellerID           *uuid.UUID               `gorm:"type:uuid" json:"reseller_id,omitempty"`
	Reseller             *resellerDomain.Reseller `gorm:"foreignKey:ResellerID" json:"reseller,omitempty"`
	DesignerID           uuid.UUID                `gorm:"type:uuid;not null" json:"designer_id"`
	Designer             *userDomain.User         `gorm:"foreignKey:DesignerID" json:"designer,omitempty"`
	CashierID            *uuid.UUID               `gorm:"type:uuid" json:"cashier_id,omitempty"`
	Cashier              *userDomain.User         `gorm:"foreignKey:CashierID" json:"cashier,omitempty"`
	CustomerName         *string                  `gorm:"type:varchar(255)" json:"customer_name,omitempty"`
	CustomerPhone        *string                  `gorm:"type:varchar(20)" json:"customer_phone,omitempty"`
	Status               string                   `gorm:"type:varchar(50);not null;default:'DRAFT'" json:"status"`
	PaymentStatus        string                   `gorm:"type:varchar(50);not null;default:'UNPAID'" json:"payment_status"`
	Notes                *string                  `gorm:"type:text" json:"notes,omitempty"`
	Deadline             *time.Time               `gorm:"type:timestamptz" json:"deadline,omitempty"`
	CancelReason         *string                  `gorm:"type:text" json:"cancel_reason,omitempty"`
	CancelledAt          *time.Time               `json:"cancelled_at,omitempty"`
	InvoicedAt           *time.Time               `json:"invoiced_at,omitempty"`
	TotalAdditionalCost  float64                  `gorm:"type:decimal(15,2);not null;default:0" json:"total_additional_cost"`
	TotalProductPrice    float64                  `gorm:"type:decimal(15,2);not null;default:0" json:"total_product_price"`
	GrandTotal           float64                  `gorm:"type:decimal(15,2);not null;default:0" json:"grand_total"`
	AmountPaid           float64                  `gorm:"type:decimal(15,2);not null;default:0" json:"amount_paid"`
	OrderItems           []OrderItem              `gorm:"foreignKey:OrderID;constraint:OnDelete:CASCADE" json:"order_items,omitempty"`
	OrderPayments        []OrderPayment           `gorm:"foreignKey:OrderID;constraint:OnDelete:CASCADE" json:"order_payments,omitempty"`
	CreatedAt            time.Time                `json:"created_at"`
	UpdatedAt            time.Time                `json:"updated_at"`
	DeletedAt            gorm.DeletedAt           `gorm:"index" json:"deleted_at,omitempty"`
}

func (o *Order) BeforeCreate(tx *gorm.DB) error {
	if o.ID == uuid.Nil {
		o.ID = uuid.New()
	}
	return nil
}

// OrderItem model
type OrderItem struct {
	ID               uuid.UUID                     `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	OrderID          uuid.UUID                     `gorm:"type:uuid;not null" json:"order_id"`
	ProductVariantID uuid.UUID                     `gorm:"type:uuid;not null" json:"product_variant_id"`
	ProductVariant   *productDomain.ProductVariant `gorm:"foreignKey:ProductVariantID" json:"product_variant,omitempty"`
	UOM              string                        `gorm:"type:varchar(50);not null" json:"uom"`
	LengthM          *float64                      `gorm:"type:decimal(10,2);column:length_m" json:"length_m,omitempty"`
	WidthM           *float64                      `gorm:"type:decimal(10,2);column:width_m" json:"width_m,omitempty"`
	Quantity         int                           `gorm:"type:int;not null" json:"quantity"`
	DesignFileURL    *string                       `gorm:"type:text" json:"design_file_url,omitempty"`
	ProductionNotes  *string                       `gorm:"type:text" json:"production_notes,omitempty"`
	PricePerUnit     float64                       `gorm:"type:decimal(15,2);not null;default:0" json:"price_per_unit"`
	AdditionalCost   float64                       `gorm:"type:decimal(15,2);not null;default:0" json:"additional_cost"`
	Subtotal         float64                       `gorm:"type:decimal(15,2);not null;default:0" json:"subtotal"`
	Finishings       []Finishing                   `gorm:"many2many:order_item_finishings;" json:"finishings,omitempty"`
	CreatedAt        time.Time                     `json:"created_at"`
	UpdatedAt        time.Time                     `json:"updated_at"`
	DeletedAt        gorm.DeletedAt                `gorm:"index" json:"deleted_at,omitempty"`
}

func (oi *OrderItem) BeforeCreate(tx *gorm.DB) error {
	if oi.ID == uuid.Nil {
		oi.ID = uuid.New()
	}
	return nil
}

// OrderPayment model
type OrderPayment struct {
	ID            uuid.UUID        `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	OrderID       uuid.UUID        `gorm:"type:uuid;not null" json:"order_id"`
	CashierID     uuid.UUID        `gorm:"type:uuid;not null" json:"cashier_id"`
	Cashier       *userDomain.User `gorm:"foreignKey:CashierID" json:"cashier,omitempty"`
	Amount        float64          `gorm:"type:decimal(15,2);not null;default:0" json:"amount"`
	PaymentMethod string           `gorm:"type:varchar(50);not null" json:"payment_method"`
	PaymentType   string           `gorm:"type:varchar(50);not null" json:"payment_type"`
	CreatedAt     time.Time        `json:"created_at"`
	UpdatedAt     time.Time        `json:"updated_at"`
	DeletedAt     gorm.DeletedAt   `gorm:"index" json:"deleted_at,omitempty"`
}

func (op *OrderPayment) BeforeCreate(tx *gorm.DB) error {
	if op.ID == uuid.Nil {
		op.ID = uuid.New()
	}
	return nil
}

type OrderReportsWidgetsRes struct {
	OmsetPenjualan  float64 `json:"omset_penjualan"`
	TotalPiutang    float64 `json:"total_piutang"`
	BelumLunasCount int64   `json:"belum_lunas_count"`
}

type SalesReportWidgetsRes struct {
	OmsetPenjualan     float64 `json:"omset_penjualan"`
	VolumeTransaksi    int64   `json:"volume_transaksi"`
	TotalProdukTerjual int64   `json:"total_produk_terjual"`
	TotalItemSKU       int64   `json:"total_item_sku"`
	LunasCount         int64   `json:"lunas_count"`
	BelumLunasCount    int64   `json:"belum_lunas_count"`
}

type SalesTrendItem struct {
	Label string  `json:"label"`
	Total float64 `json:"total"`
}

type CategorySalesItem struct {
	CategoryID   uuid.UUID `json:"category_id"`
	CategoryName string    `json:"category_name"`
	TotalSales   float64   `json:"total_sales"`
}

type ProductSalesItem struct {
	ID           uuid.UUID `json:"id"`
	ProductID    uuid.UUID `json:"product_id"`
	ProductName  string    `json:"product_name"`
	VariantName  string    `json:"variant_name"`
	CategoryID   uuid.UUID `json:"category_id"`
	CategoryName string    `json:"category_name"`
	UOM          string    `json:"uom"`
	TotalQty     int64     `json:"total_qty"`
	AvgPrice     float64   `json:"avg_price"`
	TotalRevenue float64   `json:"total_revenue"`
	OrderCount   int64     `json:"order_count"`
}

type PaymentMethodSalesItem struct {
	PaymentMethod string  `json:"payment_method"`
	TotalAmount   float64 `json:"total_amount"`
}

// OrderRepository interface
type OrderRepository interface {
	Create(ctx context.Context, order *Order) error
	Update(ctx context.Context, order *Order) error
	FindByID(ctx context.Context, id uuid.UUID) (*Order, error)
	FindAll(ctx context.Context, params request.PaginationParam, statuses []string, paymentStatuses []string, paymentMethods []string, designerID *uuid.UUID, cashierID *uuid.UUID, search string, startDate *time.Time, endDate *time.Time, customerType string, dateBy string, categoryID *uuid.UUID, isInvoiced *bool) ([]Order, int64, error)
	GetNextJobSeq(ctx context.Context, prefix string, dateStr string) (int, error)
	GetNextInvSeq(ctx context.Context, prefix string, dateStr string) (int, error)
	FindFinishingsByIDs(ctx context.Context, ids []uuid.UUID) ([]Finishing, error)
	CreateFinishing(ctx context.Context, finishing *Finishing) error
	FindAllFinishings(ctx context.Context) ([]Finishing, error)
	FindByIDWithCategoryPreload(ctx context.Context, id uuid.UUID) (*Order, error)
	CreatePayment(ctx context.Context, payment *OrderPayment) error
	FindPaymentByID(ctx context.Context, id uuid.UUID) (*OrderPayment, error)
	UpdatePayment(ctx context.Context, tx *gorm.DB, payment *OrderPayment) error
	ReplaceItems(ctx context.Context, orderID uuid.UUID, items []OrderItem) error
	GetReportsWidgets(ctx context.Context, statuses []string, paymentStatuses []string, paymentMethods []string, designerID *uuid.UUID, cashierID *uuid.UUID, search string, startDate *time.Time, endDate *time.Time, customerType string, dateBy string) (*OrderReportsWidgetsRes, error)
	GetSalesReportWidgets(ctx context.Context, statuses []string, paymentStatuses []string, paymentMethods []string, designerID *uuid.UUID, cashierID *uuid.UUID, search string, startDate *time.Time, endDate *time.Time, customerType string, dateBy string, categoryID *uuid.UUID) (*SalesReportWidgetsRes, error)
	GetSalesTrend(ctx context.Context, trendType string, statuses []string, paymentStatuses []string, paymentMethods []string, designerID *uuid.UUID, cashierID *uuid.UUID, search string, startDate *time.Time, endDate *time.Time, customerType string, dateBy string, categoryID *uuid.UUID) ([]SalesTrendItem, error)
	GetCategorySales(ctx context.Context, startDate *time.Time, endDate *time.Time, dateBy string) ([]CategorySalesItem, error)
	GetProductSales(ctx context.Context, params request.PaginationParam, statuses []string, paymentStatuses []string, paymentMethods []string, designerID *uuid.UUID, cashierID *uuid.UUID, search string, startDate *time.Time, endDate *time.Time, customerType string, dateBy string, categoryID *uuid.UUID) ([]ProductSalesItem, int64, error)
	GetPaymentMethodSales(ctx context.Context, startDate *time.Time, endDate *time.Time) ([]PaymentMethodSalesItem, error)
}

type PaymentItem struct {
	PaymentMethod string
	AmountPaid    float64
}

type OrderItemPrice struct {
	ID           uuid.UUID
	PricePerUnit float64
}

// OrderUsecase interface
type OrderUsecase interface {
	SaveDraft(ctx context.Context, order *Order) error
	SubmitToCashier(ctx context.Context, order *Order) error
	SubmitExistingToCashier(ctx context.Context, orderID uuid.UUID) error
	FindByID(ctx context.Context, id uuid.UUID) (*Order, error)
	FindAll(ctx context.Context, params request.PaginationParam, statuses []string, paymentStatuses []string, paymentMethods []string, designerID *uuid.UUID, cashierID *uuid.UUID, search string, startDate *time.Time, endDate *time.Time, customerType string, dateBy string, categoryID *uuid.UUID, isInvoiced *bool) ([]Order, int64, error)
	ProcessPayment(ctx context.Context, orderID uuid.UUID, cashierID uuid.UUID, resellerID *uuid.UUID, customerName string, customerPhone string, payments []PaymentItem, itemPrices []OrderItemPrice) (*Order, error)
	CreateFinishing(ctx context.Context, finishing *Finishing) error
	FindAllFinishings(ctx context.Context) ([]Finishing, error)
	GetSPKByID(ctx context.Context, id uuid.UUID) (*Order, error)
	Repay(ctx context.Context, orderID uuid.UUID, cashierID uuid.UUID, payments []PaymentItem) (*Order, error)
	// Temporary data-repair flow: backdated JOB-R tickets and their payments.
	CreateRepairTicket(ctx context.Context, order *Order, status string, transactionDate time.Time) error
	ProcessPaymentRepair(ctx context.Context, orderID uuid.UUID, cashierID uuid.UUID, resellerID *uuid.UUID, customerName string, customerPhone string, payments []PaymentItem, itemPrices []OrderItemPrice, paymentDate time.Time) (*Order, error)
	RepayRepair(ctx context.Context, orderID uuid.UUID, cashierID uuid.UUID, payments []PaymentItem, paymentDate time.Time) (*Order, error)
	UpdateStatus(ctx context.Context, id uuid.UUID, status string) (*Order, error)
	UpdateDraft(ctx context.Context, id uuid.UUID, order *Order) (*Order, error)
	GetReportsWidgets(ctx context.Context, statuses []string, paymentStatuses []string, paymentMethods []string, designerID *uuid.UUID, cashierID *uuid.UUID, search string, startDate *time.Time, endDate *time.Time, customerType string, dateBy string) (*OrderReportsWidgetsRes, error)
	GetSalesReportWidgets(ctx context.Context, statuses []string, paymentStatuses []string, paymentMethods []string, designerID *uuid.UUID, cashierID *uuid.UUID, search string, startDate *time.Time, endDate *time.Time, customerType string, dateBy string, categoryID *uuid.UUID) (*SalesReportWidgetsRes, error)
	GetSalesTrend(ctx context.Context, trendType string, statuses []string, paymentStatuses []string, paymentMethods []string, designerID *uuid.UUID, cashierID *uuid.UUID, search string, startDate *time.Time, endDate *time.Time, customerType string, dateBy string, categoryID *uuid.UUID) ([]SalesTrendItem, error)
	GetCategorySales(ctx context.Context, startDate *time.Time, endDate *time.Time, dateBy string) ([]CategorySalesItem, error)
	GetProductSales(ctx context.Context, params request.PaginationParam, statuses []string, paymentStatuses []string, paymentMethods []string, designerID *uuid.UUID, cashierID *uuid.UUID, search string, startDate *time.Time, endDate *time.Time, customerType string, dateBy string, categoryID *uuid.UUID) ([]ProductSalesItem, int64, error)
	GetPaymentMethodSales(ctx context.Context, startDate *time.Time, endDate *time.Time) ([]PaymentMethodSalesItem, error)
	Refund(ctx context.Context, id uuid.UUID, cashierID uuid.UUID, paymentMethod string, amount float64, reason string) (*Order, error)
	Cancel(ctx context.Context, id uuid.UUID, reason string) (*Order, error)
	MergeOrder(ctx context.Context, targetOrderID uuid.UUID, sourceOrderID uuid.UUID) (*Order, error)
	UpdatePaymentMethod(ctx context.Context, orderID uuid.UUID, paymentID uuid.UUID, newPaymentMethod string) (*Order, error)
}

package dto

import "github.com/google/uuid"

type OrderItemReq struct {
	ProductVariantID uuid.UUID   `json:"product_variant_id" validate:"required"`
	UOM              string      `json:"uom" validate:"required,oneof=pcs m2 m_lari box"`
	LengthM          *float64    `json:"length_m" validate:"omitempty,numeric,gt=0"`
	WidthM           *float64    `json:"width_m" validate:"omitempty,numeric,gt=0"`
	Quantity         int         `json:"quantity" validate:"required,gt=0"`
	DesignFileURL    *string     `json:"design_file_url" validate:"omitempty,url"`
	ProductionNotes  *string     `json:"production_notes" validate:"omitempty"`
	FinishingIDs     []uuid.UUID `json:"finishing_ids" validate:"omitempty"`
	PricePerUnit     *float64    `json:"price_per_unit" validate:"omitempty,numeric,gte=0"`
}

type CreateOrderReq struct {
	DesignerID    uuid.UUID      `json:"designer_id,omitempty" validate:"omitempty"`
	ResellerID    *uuid.UUID     `json:"reseller_id" validate:"omitempty"`
	CustomerName  *string        `json:"customer_name" validate:"omitempty"`
	CustomerPhone *string        `json:"customer_phone" validate:"omitempty"`
	Deadline      *string        `json:"deadline" validate:"omitempty"`
	Notes         *string        `json:"notes" validate:"omitempty"`
	Items         []OrderItemReq `json:"items" validate:"required,dive"`
	// Temporary data-repair: real ticket time (WIB), only for the data-repair role.
	TransactionDate *string `json:"transaction_date,omitempty"`
}

type PaymentItemReq struct {
	PaymentMethod string  `json:"payment_method" validate:"required,oneof=cash qris transfer tempo"`
	AmountPaid    float64 `json:"amount_paid" validate:"required,numeric,gt=0"`
}

type OrderItemPriceReq struct {
	ID           uuid.UUID `json:"id" validate:"required"`
	PricePerUnit float64   `json:"price_per_unit" validate:"numeric,gte=0"`
}

type PaymentProcessReq struct {
	ResellerID    *uuid.UUID          `json:"reseller_id" validate:"omitempty"`
	CustomerName  string              `json:"customer_name" validate:"required"`
	CustomerPhone string              `json:"customer_phone" validate:"required"`
	Payments      []PaymentItemReq    `json:"payments" validate:"required,min=1,dive"`
	Items         []OrderItemPriceReq `json:"items" validate:"omitempty,dive"`
	// Temporary data-repair: real payment time (WIB), only for the data-repair role.
	TransactionDate *string `json:"transaction_date,omitempty"`
}

type OrderRepayReq struct {
	Payments []PaymentItemReq `json:"payments" validate:"required,min=1,dive"`
	// Temporary data-repair: real payment time (WIB), only for the data-repair role.
	TransactionDate *string `json:"transaction_date,omitempty"`
}

type CreateFinishingReq struct {
	Name  string  `json:"name" validate:"required"`
	Price float64 `json:"price" validate:"required,numeric,gte=0"`
}

type FinishingRes struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	Price float64  `json:"price"`
}

type OrderItemRes struct {
	ID               uuid.UUID      `json:"id"`
	ProductVariantID uuid.UUID      `json:"product_variant_id"`
	ProductName      string         `json:"product_name"`
	VariantName      string         `json:"variant_name"`
	CategoryID           *uuid.UUID     `json:"category_id,omitempty"`
	CategoryName         string         `json:"category_name,omitempty"`
	CategoryIsProduction bool           `json:"category_is_production"`
	UOM                  string         `json:"uom"`
	LengthM          *float64       `json:"length_m,omitempty"`
	WidthM           *float64       `json:"width_m,omitempty"`
	Quantity         int            `json:"quantity"`
	DesignFileURL    *string        `json:"design_file_url,omitempty"`
	ProductionNotes  *string        `json:"production_notes,omitempty"`
	PricePerUnit     float64        `json:"price_per_unit"`
	AdditionalCost   float64        `json:"additional_cost"`
	Subtotal         float64        `json:"subtotal"`
	Finishings       []FinishingRes `json:"finishings,omitempty"`
}

type OrderPaymentRes struct {
	ID            uuid.UUID `json:"id"`
	CashierID     uuid.UUID `json:"cashier_id"`
	CashierName   string    `json:"cashier_name"`
	Amount        float64   `json:"amount"`
	PaymentMethod string    `json:"payment_method"`
	PaymentType   string    `json:"payment_type"`
	PaymentNumber int       `json:"payment_number"`
	CreatedAt     string    `json:"created_at"`
}

type ResellerRes struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Phone       string    `json:"phone"`
	Email       *string   `json:"email,omitempty"`
	Address     string    `json:"address"`
	CreditLimit float64   `json:"credit_limit"`
}

type OrderRes struct {
	ID                  uuid.UUID         `json:"id"`
	JobNumber           string            `json:"job_number"`
	InvoiceNumber       *string           `json:"invoice_number"`
	ResellerID          *uuid.UUID        `json:"reseller_id"`
	ResellerName        *string           `json:"reseller_name"`
	Reseller            *ResellerRes      `json:"reseller"`
	DesignerID          uuid.UUID         `json:"designer_id"`
	DesignerName        string            `json:"designer_name"`
	CashierID           *uuid.UUID        `json:"cashier_id"`
	CashierName         *string           `json:"cashier_name"`
	CustomerName        *string           `json:"customer_name"`
	CustomerPhone       *string           `json:"customer_phone"`
	Status              string            `json:"status"`
	PaymentStatus       string            `json:"payment_status"`
	Notes               *string           `json:"notes,omitempty"`
	Deadline            *string           `json:"deadline,omitempty"`
	CancelReason        *string           `json:"cancel_reason,omitempty"`
	CancelledAt         *string           `json:"cancelled_at,omitempty"`
	InvoicedAt          *string           `json:"invoiced_at,omitempty"`
	TotalAdditionalCost float64           `json:"total_additional_cost"`
	TotalProductPrice   float64           `json:"total_product_price"`
	GrandTotal          float64           `json:"grand_total"`
	AmountPaid          float64           `json:"amount_paid"`
	RemainingDebt       float64           `json:"remaining_debt"`
	PendingRefund       float64           `json:"pending_refund"`
	HasRefund           bool              `json:"has_refund"`
	RefundAmount        float64           `json:"refund_amount"`
	OrderItems          []OrderItemRes    `json:"order_items,omitempty"`
	OrderPayments       []OrderPaymentRes `json:"order_payments,omitempty"`
	CreatedAt           string            `json:"created_at"`
	UpdatedAt           string            `json:"updated_at"`
}

type UpdateOrderStatusReq struct {
	Status string `json:"status" validate:"required,oneof=DRAFT PENDING_PAYMENT IN_PRODUCTION READY_FOR_PICKUP COMPLETED CANCELLED REFUND"`
}

type OrderReportsStatusNotaRes struct {
	Lunas      int64 `json:"lunas"`
	BelumLunas int64 `json:"belum_lunas"`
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

type RefundReq struct {
	PaymentMethod string  `json:"payment_method" validate:"required,oneof=cash qris transfer"`
	Amount        float64 `json:"amount" validate:"required,numeric,gt=0"`
	Reason        string  `json:"reason" validate:"omitempty"`
}

type CancelOrderReq struct {
	Reason string `json:"reason" validate:"required"`
}

type MergeOrderReq struct {
	SourceOrderID uuid.UUID `json:"source_order_id" validate:"required"`
}

type UpdatePaymentMethodReq struct {
	PaymentMethod string `json:"payment_method" validate:"required,oneof=cash qris transfer"`
}

type SalesTrendItemRes struct {
	Label string  `json:"label"`
	Total float64 `json:"total"`
}

type CategorySalesRes struct {
	CategoryID   uuid.UUID `json:"category_id"`
	CategoryName string    `json:"category_name"`
	TotalSales   float64   `json:"total_sales"`
}

type ProductSalesItemRes struct {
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

type PaymentMethodSalesRes struct {
	PaymentMethod string  `json:"payment_method"`
	TotalAmount   float64 `json:"total_amount"`
}



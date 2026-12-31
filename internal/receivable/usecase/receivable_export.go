package usecase

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/bagusyanuar/erp-digital-printing-be/internal/receivable/domain"
	"github.com/bagusyanuar/erp-digital-printing-be/pkg/request"
	"github.com/xuri/excelize/v2"
)

// exportRowLimit: export tidak dipaginasi; batas atas sama dengan export arus kas.
const exportRowLimit = 100000

const dateTimeLayout = "2006-01-02 15:04:05"

// ExportExcel membuat file Excel piutang sesuai tab & filter yang sedang aktif di halaman.
//   - Tab aktif:   sheet "Rekap per Pelanggan" + "Detail Nota" (dengan umur piutang).
//   - Tab riwayat: sheet "Riwayat Lunas".
func (u *receivableUsecase) ExportExcel(ctx context.Context, filter domain.ReceivableExportFilter) (*excelize.File, error) {
	params := request.PaginationParam{Page: 1, Limit: exportRowLimit}
	now := time.Now()

	f := excelize.NewFile()
	st, err := newExportStyles(f)
	if err != nil {
		_ = f.Close()
		return nil, err
	}

	if filter.Tab == domain.ExportTabHistory {
		settled, _, err := u.repo.FindSettledInvoices(ctx, params, filter.Search, filter.StartDate, filter.EndDate)
		if err != nil {
			_ = f.Close()
			return nil, fmt.Errorf("failed to fetch settled receivables: %w", err)
		}
		if err := writeSettledSheet(f, st, settled, filter, now); err != nil {
			_ = f.Close()
			return nil, err
		}
		return f, nil
	}

	customers, _, err := u.repo.FindCustomerReceivables(ctx, params, filter.Search, filter.Status, filter.StartDate, filter.EndDate)
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("failed to fetch customer receivables: %w", err)
	}
	if err := writeActiveSheets(f, st, customers, filter, now); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

// ---------------------------------------------------------------------------
// Tab aktif
// ---------------------------------------------------------------------------

func writeActiveSheets(f *excelize.File, st exportStyles, customers []domain.CustomerReceivable, filter domain.ReceivableExportFilter, now time.Time) error {
	const summarySheet = "Rekap per Pelanggan"
	const detailSheet = "Detail Nota"

	if err := f.SetSheetName("Sheet1", summarySheet); err != nil {
		return fmt.Errorf("failed to rename sheet: %w", err)
	}
	if _, err := f.NewSheet(detailSheet); err != nil {
		return fmt.Errorf("failed to create sheet: %w", err)
	}
	f.SetActiveSheet(0)

	info := filterInfo(filter, now, "Tgl order")

	// ---- Sheet 1: Rekap per Pelanggan ----
	summaryHeaders := []string{
		"No.", "Pelanggan", "No. HP", "Tipe", "Jumlah Nota",
		"Total Tagihan", "Sudah Dibayar", "Sisa Piutang", "Nota Tertua", "Umur Terlama (hari)",
	}
	writeSheetHeader(f, st, summarySheet, "REKAP PIUTANG PELANGGAN", info, summaryHeaders)
	setColWidths(f, summarySheet, []float64{6, 30, 18, 12, 12, 18, 18, 18, 14, 14})

	var sumTotal, sumPaid, sumRemaining float64
	var sumInvoices int
	row := headerRow + 1
	for i, c := range customers {
		oldest, oldestAge := oldestInvoice(c.Invoices, now)

		setRow(f, summarySheet, row, []cellValue{
			{i + 1, st.center},
			{c.CustomerName, st.text},
			{c.CustomerPhone, st.text},
			{customerTypeLabel(c.CustomerType), st.center},
			{c.UnpaidInvoicesCount, st.center},
			{c.TotalAmount, st.number},
			{c.TotalPaid, st.number},
			{c.TotalRemaining, st.numberBold},
			{oldest, st.center},
			{oldestAge, st.center},
		})

		sumInvoices += c.UnpaidInvoicesCount
		sumTotal += c.TotalAmount
		sumPaid += c.TotalPaid
		sumRemaining += c.TotalRemaining
		row++
	}
	writeTotalRow(f, st, summarySheet, row, 4, []any{sumInvoices, sumTotal, sumPaid, sumRemaining, "", ""})
	finishSheet(f, summarySheet, len(summaryHeaders), row-1)

	// ---- Sheet 2: Detail Nota ----
	detailHeaders := []string{
		"No.", "Pelanggan", "No. HP", "No. Nota", "No. SPK", "Tgl Order", "Umur (hari)",
		"Total Tagihan", "Sudah Dibayar", "Sisa Piutang", "Status", "Catatan",
	}
	writeSheetHeader(f, st, detailSheet, "DETAIL NOTA PIUTANG", info, detailHeaders)
	setColWidths(f, detailSheet, []float64{6, 28, 18, 20, 18, 18, 12, 18, 18, 18, 16, 32})

	var dTotal, dPaid, dRemaining float64
	row = headerRow + 1
	no := 1
	for _, c := range customers {
		// Urutan pelanggan sama dengan rekap (sisa terbesar dulu); nota per pelanggan: tertua dulu.
		invoices := append([]domain.ReceivableInvoiceItem(nil), c.Invoices...)
		sort.SliceStable(invoices, func(a, b int) bool { return invoices[a].OrderDate < invoices[b].OrderDate })

		for _, inv := range invoices {
			notes := ""
			if inv.Notes != nil {
				notes = strings.TrimSpace(*inv.Notes)
			}
			setRow(f, detailSheet, row, []cellValue{
				{no, st.center},
				{c.CustomerName, st.text},
				{c.CustomerPhone, st.text},
				{inv.InvoiceNumber, st.text},
				{inv.JobNumber, st.text},
				{formatDateTime(inv.OrderDate), st.center},
				{ageInDays(inv.OrderDate, now), st.center},
				{inv.TotalAmount, st.number},
				{inv.AmountPaid, st.number},
				{inv.RemainingAmount, st.numberBold},
				{paymentStatusLabel(inv.PaymentStatus), st.center},
				{notes, st.text},
			})
			dTotal += inv.TotalAmount
			dPaid += inv.AmountPaid
			dRemaining += inv.RemainingAmount
			row++
			no++
		}
	}
	writeTotalRow(f, st, detailSheet, row, 7, []any{dTotal, dPaid, dRemaining, "", ""})
	finishSheet(f, detailSheet, len(detailHeaders), row-1)

	return nil
}

// ---------------------------------------------------------------------------
// Tab riwayat lunas
// ---------------------------------------------------------------------------

func writeSettledSheet(f *excelize.File, st exportStyles, settled []domain.SettledInvoiceReceivable, filter domain.ReceivableExportFilter, now time.Time) error {
	const sheet = "Riwayat Lunas"
	if err := f.SetSheetName("Sheet1", sheet); err != nil {
		return fmt.Errorf("failed to rename sheet: %w", err)
	}

	headers := []string{
		"No.", "Tgl Lunas", "Tgl Order", "No. Nota", "No. SPK", "Pelanggan", "No. HP", "Tipe",
		"Total Tagihan", "Total Dibayar", "Metode Bayar", "Catatan",
	}
	// Sama dengan halaman: filter tanggal di tab ini memakai tanggal order.
	writeSheetHeader(f, st, sheet, "RIWAYAT PIUTANG LUNAS", filterInfo(filter, now, "Tgl order"), headers)
	setColWidths(f, sheet, []float64{6, 18, 18, 20, 18, 28, 18, 12, 18, 18, 14, 32})

	var sumTotal, sumPaid float64
	row := headerRow + 1
	for i, s := range settled {
		notes := ""
		if s.Notes != nil {
			notes = strings.TrimSpace(*s.Notes)
		}
		setRow(f, sheet, row, []cellValue{
			{i + 1, st.center},
			{formatDateTime(s.SettledDate), st.center},
			{formatDateTime(s.OrderDate), st.center},
			{s.InvoiceNumber, st.text},
			{s.JobNumber, st.text},
			{s.CustomerName, st.text},
			{s.CustomerPhone, st.text},
			{customerTypeLabel(s.CustomerType), st.center},
			{s.TotalAmount, st.number},
			{s.AmountPaid, st.number},
			{paymentMethodLabel(s.PaymentMethod), st.center},
			{notes, st.text},
		})
		sumTotal += s.TotalAmount
		sumPaid += s.AmountPaid
		row++
	}
	writeTotalRow(f, st, sheet, row, 8, []any{sumTotal, sumPaid, "", ""})
	finishSheet(f, sheet, len(headers), row-1)

	return nil
}

// ---------------------------------------------------------------------------
// Helper umum
// ---------------------------------------------------------------------------

// Baris 1 judul, 2-3 info filter, 5 header tabel, data mulai baris 6.
const headerRow = 5

type exportStyles struct {
	title, info, header, text, center, number, numberBold, totalLabel, totalNumber int
}

type cellValue struct {
	value any
	style int
}

func newExportStyles(f *excelize.File) (exportStyles, error) {
	numFmt := "#,##0"
	border := func(color string) []excelize.Border {
		return []excelize.Border{
			{Type: "top", Color: color, Style: 1},
			{Type: "bottom", Color: color, Style: 1},
			{Type: "left", Color: color, Style: 1},
			{Type: "right", Color: color, Style: 1},
		}
	}
	totalBorder := []excelize.Border{
		{Type: "top", Color: "1F2937", Style: 1},
		{Type: "bottom", Color: "1F2937", Style: 6},
		{Type: "left", Color: "1F2937", Style: 1},
		{Type: "right", Color: "1F2937", Style: 1},
	}
	totalFill := excelize.Fill{Type: "pattern", Color: []string{"F3F4F6"}, Pattern: 1}

	var firstErr error
	mk := func(style *excelize.Style) int {
		id, err := f.NewStyle(style)
		if err != nil && firstErr == nil {
			firstErr = err
		}
		return id
	}

	st := exportStyles{
		title: mk(&excelize.Style{
			Font:      &excelize.Font{Bold: true, Color: "1E3A8A", Size: 14},
			Alignment: &excelize.Alignment{Horizontal: "left", Vertical: "center"},
		}),
		info: mk(&excelize.Style{
			Font:      &excelize.Font{Color: "4B5563", Size: 10, Italic: true},
			Alignment: &excelize.Alignment{Horizontal: "left", Vertical: "center"},
		}),
		header: mk(&excelize.Style{
			Font:      &excelize.Font{Bold: true, Color: "FFFFFF", Size: 11},
			Fill:      excelize.Fill{Type: "pattern", Color: []string{"1E3A8A"}, Pattern: 1},
			Alignment: &excelize.Alignment{Horizontal: "center", Vertical: "center", WrapText: true},
			Border:    border("D1D5DB"),
		}),
		text: mk(&excelize.Style{
			Alignment: &excelize.Alignment{Horizontal: "left", Vertical: "center"},
			Border:    border("E5E7EB"),
		}),
		center: mk(&excelize.Style{
			Alignment: &excelize.Alignment{Horizontal: "center", Vertical: "center"},
			Border:    border("E5E7EB"),
		}),
		number: mk(&excelize.Style{
			CustomNumFmt: &numFmt,
			Alignment:    &excelize.Alignment{Horizontal: "right", Vertical: "center"},
			Border:       border("E5E7EB"),
		}),
		numberBold: mk(&excelize.Style{
			Font:         &excelize.Font{Bold: true, Color: "B91C1C"},
			CustomNumFmt: &numFmt,
			Alignment:    &excelize.Alignment{Horizontal: "right", Vertical: "center"},
			Border:       border("E5E7EB"),
		}),
		totalLabel: mk(&excelize.Style{
			Font:      &excelize.Font{Bold: true, Color: "1F2937"},
			Fill:      totalFill,
			Alignment: &excelize.Alignment{Horizontal: "center", Vertical: "center"},
			Border:    totalBorder,
		}),
		totalNumber: mk(&excelize.Style{
			Font:         &excelize.Font{Bold: true, Color: "1F2937"},
			Fill:         totalFill,
			CustomNumFmt: &numFmt,
			Alignment:    &excelize.Alignment{Horizontal: "right", Vertical: "center"},
			Border:       totalBorder,
		}),
	}
	if firstErr != nil {
		return st, fmt.Errorf("failed to create excel style: %w", firstErr)
	}
	return st, nil
}

func writeSheetHeader(f *excelize.File, st exportStyles, sheet, title string, info []string, headers []string) {
	_ = f.SetRowHeight(sheet, 1, 24)
	_ = f.SetCellValue(sheet, "A1", title)
	_ = f.SetCellStyle(sheet, "A1", "A1", st.title)
	for i, line := range info {
		cell := fmt.Sprintf("A%d", i+2)
		_ = f.SetCellValue(sheet, cell, line)
		_ = f.SetCellStyle(sheet, cell, cell, st.info)
	}

	_ = f.SetRowHeight(sheet, headerRow, 30)
	for i, h := range headers {
		cell, _ := excelize.CoordinatesToCellName(i+1, headerRow)
		_ = f.SetCellValue(sheet, cell, h)
		_ = f.SetCellStyle(sheet, cell, cell, st.header)
	}
}

func setColWidths(f *excelize.File, sheet string, widths []float64) {
	for i, w := range widths {
		col, _ := excelize.ColumnNumberToName(i + 1)
		_ = f.SetColWidth(sheet, col, col, w)
	}
}

func setRow(f *excelize.File, sheet string, row int, cells []cellValue) {
	for i, c := range cells {
		cell, _ := excelize.CoordinatesToCellName(i+1, row)
		_ = f.SetCellValue(sheet, cell, c.value)
		_ = f.SetCellStyle(sheet, cell, cell, c.style)
	}
}

// writeTotalRow: label "TOTAL" di kolom 1..labelCols (digabung), lalu nilai mulai kolom labelCols+1.
func writeTotalRow(f *excelize.File, st exportStyles, sheet string, row, labelCols int, values []any) {
	first, _ := excelize.CoordinatesToCellName(1, row)
	last, _ := excelize.CoordinatesToCellName(labelCols, row)
	_ = f.MergeCell(sheet, first, last)
	_ = f.SetCellValue(sheet, first, "TOTAL")
	_ = f.SetCellStyle(sheet, first, last, st.totalLabel)

	for i, v := range values {
		cell, _ := excelize.CoordinatesToCellName(labelCols+1+i, row)
		_ = f.SetCellValue(sheet, cell, v)
		style := st.totalNumber
		if s, ok := v.(string); ok && s == "" {
			style = st.totalLabel
		}
		_ = f.SetCellStyle(sheet, cell, cell, style)
	}
}

// finishSheet: header tabel tetap terlihat saat scroll, dan filter kolom aktif di header.
func finishSheet(f *excelize.File, sheet string, cols, lastDataRow int) {
	_ = f.SetPanes(sheet, &excelize.Panes{
		Freeze:      true,
		YSplit:      headerRow,
		TopLeftCell: fmt.Sprintf("A%d", headerRow+1),
		ActivePane:  "bottomLeft",
	})
	if lastDataRow > headerRow {
		lastCol, _ := excelize.ColumnNumberToName(cols)
		_ = f.AutoFilter(sheet, fmt.Sprintf("A%d:%s%d", headerRow, lastCol, lastDataRow), nil)
	}
}

func filterInfo(filter domain.ReceivableExportFilter, now time.Time, dateLabel string) []string {
	period := "Semua tanggal"
	if filter.StartDate != nil && filter.EndDate != nil {
		start, end := filter.StartDate.Format("02/01/2006"), filter.EndDate.Format("02/01/2006")
		if start == end {
			period = start
		} else {
			period = start + " s/d " + end
		}
	}

	parts := []string{fmt.Sprintf("%s: %s", dateLabel, period)}
	if filter.Tab != domain.ExportTabHistory {
		switch strings.ToUpper(strings.TrimSpace(filter.Status)) {
		case "PARTIAL":
			parts = append(parts, "Status: Bayar Sebagian")
		case "UNPAID":
			parts = append(parts, "Status: Belum Bayar")
		default:
			parts = append(parts, "Status: Semua")
		}
	}
	if s := strings.TrimSpace(filter.Search); s != "" {
		parts = append(parts, fmt.Sprintf("Pencarian: \"%s\"", s))
	}

	return []string{
		strings.Join(parts, "  |  "),
		"Dicetak: " + now.Format("02/01/2006 15:04"),
	}
}

func parseDateTime(s string) (time.Time, bool) {
	t, err := time.ParseInLocation(dateTimeLayout, s, time.Local)
	return t, err == nil
}

func formatDateTime(s string) string {
	if t, ok := parseDateTime(s); ok {
		return t.Format("02/01/2006 15:04")
	}
	return s
}

// ageInDays: jumlah hari kalender sejak tanggal order sampai hari ini (order hari ini = 0).
func ageInDays(orderDate string, now time.Time) any {
	t, ok := parseDateTime(orderDate)
	if !ok {
		return ""
	}
	day := func(x time.Time) time.Time { return time.Date(x.Year(), x.Month(), x.Day(), 0, 0, 0, 0, time.Local) }
	days := int(day(now).Sub(day(t)).Hours() / 24)
	if days < 0 {
		days = 0
	}
	return days
}

func oldestInvoice(invoices []domain.ReceivableInvoiceItem, now time.Time) (string, any) {
	oldest := ""
	for _, inv := range invoices {
		if oldest == "" || inv.OrderDate < oldest {
			oldest = inv.OrderDate
		}
	}
	if oldest == "" {
		return "", ""
	}
	t, ok := parseDateTime(oldest)
	if !ok {
		return oldest, ""
	}
	return t.Format("02/01/2006"), ageInDays(oldest, now)
}

func customerTypeLabel(t string) string {
	if t == "RESELLER" {
		return "Reseller"
	}
	return "Umum"
}

func paymentStatusLabel(s string) string {
	switch s {
	case "UNPAID":
		return "Belum Bayar"
	case "PARTIAL_PAID":
		return "Bayar Sebagian"
	case "PAID":
		return "Lunas"
	}
	return s
}

func paymentMethodLabel(m string) string {
	switch strings.ToLower(m) {
	case "cash":
		return "Tunai"
	case "transfer":
		return "Transfer"
	case "qris":
		return "QRIS"
	case "split":
		return "Campuran"
	}
	return strings.ToUpper(m)
}

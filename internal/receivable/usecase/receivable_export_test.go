package usecase

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/bagusyanuar/erp-digital-printing-be/internal/receivable/domain"
	"github.com/bagusyanuar/erp-digital-printing-be/pkg/request"
	"github.com/google/uuid"
	"github.com/xuri/excelize/v2"
	"go.uber.org/zap"
)

// Nilai sel apa adanya (tanpa format angka "#,##0").
var excelizeRaw = excelize.Options{RawCellValue: true}

type fakeReceivableRepo struct {
	customers   []domain.CustomerReceivable
	settled     []domain.SettledInvoiceReceivable
	gotLimit    int
	gotStatus   string
	gotSearch   string
	gotStartNil bool
}

func (r *fakeReceivableRepo) FindCustomerReceivables(_ context.Context, p request.PaginationParam, search, status string, start, _ *time.Time) ([]domain.CustomerReceivable, int64, error) {
	r.gotLimit, r.gotSearch, r.gotStatus, r.gotStartNil = p.GetLimit(), search, status, start == nil
	return r.customers, int64(len(r.customers)), nil
}

func (r *fakeReceivableRepo) FindSettledInvoices(_ context.Context, p request.PaginationParam, search string, start, _ *time.Time) ([]domain.SettledInvoiceReceivable, int64, error) {
	r.gotLimit, r.gotSearch, r.gotStartNil = p.GetLimit(), search, start == nil
	return r.settled, int64(len(r.settled)), nil
}

func (r *fakeReceivableRepo) GetSummary(context.Context) (*domain.CustomerReceivableSummary, error) {
	return &domain.CustomerReceivableSummary{}, nil
}

func daysAgo(n int) string {
	return time.Now().AddDate(0, 0, -n).Format(dateTimeLayout)
}

func TestExportExcelActive(t *testing.T) {
	note := "cetak ulang"
	repo := &fakeReceivableRepo{customers: []domain.CustomerReceivable{
		{
			CustomerName: "Budi", CustomerPhone: "08123", CustomerType: "RETAIL",
			UnpaidInvoicesCount: 2, TotalAmount: 300000, TotalPaid: 50000, TotalRemaining: 250000,
			Invoices: []domain.ReceivableInvoiceItem{
				{ID: uuid.New(), InvoiceNumber: "INV/2", JobNumber: "JOB/2", OrderDate: daysAgo(3), TotalAmount: 100000, AmountPaid: 50000, RemainingAmount: 50000, PaymentStatus: "PARTIAL_PAID"},
				{ID: uuid.New(), InvoiceNumber: "INV/1", JobNumber: "JOB/1", OrderDate: daysAgo(10), TotalAmount: 200000, RemainingAmount: 200000, PaymentStatus: "UNPAID", Notes: &note},
			},
		},
		{
			CustomerName: "Toko Reseller", CustomerPhone: "-", CustomerType: "RESELLER",
			UnpaidInvoicesCount: 1, TotalAmount: 75000, TotalRemaining: 75000,
			Invoices: []domain.ReceivableInvoiceItem{
				{ID: uuid.New(), InvoiceNumber: "INV/3", JobNumber: "JOB/3", OrderDate: daysAgo(0), TotalAmount: 75000, RemainingAmount: 75000, PaymentStatus: "UNPAID"},
			},
		},
	}}
	uc := NewReceivableUsecase(repo, zap.NewNop())

	f, err := uc.ExportExcel(context.Background(), domain.ReceivableExportFilter{Tab: domain.ExportTabActive, Status: "UNPAID", Search: "bu"})
	if err != nil {
		t.Fatalf("ExportExcel: %v", err)
	}
	defer f.Close()

	if repo.gotLimit != exportRowLimit || repo.gotStatus != "UNPAID" || repo.gotSearch != "bu" || !repo.gotStartNil {
		t.Fatalf("filter tidak diteruskan ke repo: %+v", repo)
	}
	if got := f.GetSheetList(); len(got) != 2 || got[0] != "Rekap per Pelanggan" || got[1] != "Detail Nota" {
		t.Fatalf("sheet = %v", got)
	}

	cell := func(sheet, ref string) string {
		v, err := f.GetCellValue(sheet, ref)
		if err != nil {
			t.Fatalf("GetCellValue %s!%s: %v", sheet, ref, err)
		}
		return v
	}
	rawCell := func(sheet, ref string) string {
		v, err := f.GetCellValue(sheet, ref, excelizeRaw)
		if err != nil {
			t.Fatalf("GetCellValue %s!%s: %v", sheet, ref, err)
		}
		return v
	}

	// Rekap: baris data 6-7, total 8.
	rekap := "Rekap per Pelanggan"
	if v := cell(rekap, "A2"); v != `Tgl order: Semua tanggal  |  Status: Belum Bayar  |  Pencarian: "bu"` {
		t.Errorf("info filter = %q", v)
	}
	if v := cell(rekap, "B6"); v != "Budi" {
		t.Errorf("B6 = %q", v)
	}
	if v := cell(rekap, "D7"); v != "Reseller" {
		t.Errorf("D7 = %q", v)
	}
	if v := cell(rekap, "J6"); v != "10" {
		t.Errorf("umur terlama Budi = %q, want 10", v)
	}
	if v := cell(rekap, "A8"); v != "TOTAL" {
		t.Errorf("A8 = %q", v)
	}
	if v := rawCell(rekap, "H8"); v != "325000" {
		t.Errorf("total sisa = %q, want 325000", v)
	}
	if v := rawCell(rekap, "E8"); v != "3" {
		t.Errorf("total nota = %q, want 3", v)
	}

	// Detail: nota Budi urut tertua dulu, lalu nota reseller.
	detail := "Detail Nota"
	wantOrder := []string{"INV/1", "INV/2", "INV/3"}
	for i, want := range wantOrder {
		ref := "D" + string(rune('6'+i))
		if v := cell(detail, ref); v != want {
			t.Errorf("%s = %q, want %q", ref, v, want)
		}
	}
	if v := cell(detail, "G6"); v != "10" {
		t.Errorf("umur INV/1 = %q, want 10", v)
	}
	if v := cell(detail, "G8"); v != "0" {
		t.Errorf("umur INV/3 = %q, want 0", v)
	}
	if v := cell(detail, "K6"); v != "Belum Bayar" {
		t.Errorf("status INV/1 = %q", v)
	}
	if v := cell(detail, "L6"); v != note {
		t.Errorf("catatan INV/1 = %q", v)
	}
	if v := rawCell(detail, "J9"); v != "325000" {
		t.Errorf("total sisa detail = %q, want 325000", v)
	}

	saveSample(t, f, "piutang-aktif.xlsx")
}

func TestExportExcelHistory(t *testing.T) {
	repo := &fakeReceivableRepo{settled: []domain.SettledInvoiceReceivable{
		{ID: uuid.New(), CustomerName: "Sari", CustomerPhone: "0812", CustomerType: "RETAIL", InvoiceNumber: "INV/9", JobNumber: "JOB/9",
			OrderDate: "2026-12-01 10:00:00", SettledDate: "2026-12-05 14:30:00", TotalAmount: 120000, AmountPaid: 120000, PaymentMethod: "qris"},
		{ID: uuid.New(), CustomerName: "Agus", CustomerPhone: "-", CustomerType: "RESELLER", InvoiceNumber: "INV/8", JobNumber: "JOB/8",
			OrderDate: "2026-12-02 09:00:00", SettledDate: "2026-12-03 09:00:00", TotalAmount: 80000, AmountPaid: 80000, PaymentMethod: "split"},
	}}
	uc := NewReceivableUsecase(repo, zap.NewNop())

	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.Local)
	end := time.Date(2026, 12, 31, 23, 59, 59, 0, time.Local)
	f, err := uc.ExportExcel(context.Background(), domain.ReceivableExportFilter{Tab: domain.ExportTabHistory, StartDate: &start, EndDate: &end})
	if err != nil {
		t.Fatalf("ExportExcel: %v", err)
	}
	defer f.Close()

	sheet := "Riwayat Lunas"
	if got := f.GetSheetList(); len(got) != 1 || got[0] != sheet {
		t.Fatalf("sheet = %v", got)
	}
	checks := map[string]string{
		"A2": "Tgl order: 01/12/2026 s/d 31/12/2026",
		"B6": "05/12/2026 14:30",
		"D6": "INV/9",
		"K6": "QRIS",
		"K7": "Campuran",
		"H7": "Reseller",
		"A8": "TOTAL",
	}
	for ref, want := range checks {
		if v, _ := f.GetCellValue(sheet, ref); v != want {
			t.Errorf("%s = %q, want %q", ref, v, want)
		}
	}
	if v, _ := f.GetCellValue(sheet, "I8", excelizeRaw); v != "200000" {
		t.Errorf("total tagihan = %q, want 200000", v)
	}

	saveSample(t, f, "piutang-lunas.xlsx")
}

func TestExportExcelEmpty(t *testing.T) {
	uc := NewReceivableUsecase(&fakeReceivableRepo{}, zap.NewNop())
	for _, tab := range []string{domain.ExportTabActive, domain.ExportTabHistory} {
		f, err := uc.ExportExcel(context.Background(), domain.ReceivableExportFilter{Tab: tab})
		if err != nil {
			t.Fatalf("%s: %v", tab, err)
		}
		_ = f.Close()
	}
}

// saveSample menyimpan file contoh kalau RECEIVABLE_EXPORT_SAMPLE_DIR di-set (untuk dicek manual di Excel).
func saveSample(t *testing.T, f *excelize.File, name string) {
	t.Helper()
	dir := os.Getenv("RECEIVABLE_EXPORT_SAMPLE_DIR")
	if dir == "" {
		return
	}
	if err := f.SaveAs(dir + "/" + name); err != nil {
		t.Fatalf("SaveAs: %v", err)
	}
}

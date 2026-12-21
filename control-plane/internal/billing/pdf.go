package billing

import (
	"bytes"
	"fmt"
	"strings"
	"time"
)

// InvoiceDoc is what an invoice PDF says.
type InvoiceDoc struct {
	Number      string
	Issued      time.Time
	Status      string // paid, open or void
	OrgName     string
	OrgSlug     string
	BilledTo    string
	PlanName    string
	Interval    string // month or year
	PeriodStart time.Time
	PeriodEnd   time.Time
	AmountCents int64
	Issuer      string // the platform's name and address, from configuration
}

// money formats cents as dollars: 1200 -> "$12.00".
func money(c int64) string { return fmt.Sprintf("$%d.%02d", c/100, c%100) }

// pdfText escapes a string for a PDF literal; anything outside printable ASCII becomes "?" (the built-in Helvetica has
// no other encoding the document declares).
func pdfText(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '(' || r == ')' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r >= 32 && r < 127:
			b.WriteRune(r)
		default:
			b.WriteByte('?')
		}
	}
	return b.String()
}

// RenderInvoice writes a one-page PDF (1.4, the standard Helvetica fonts, nothing embedded).
func RenderInvoice(d InvoiceDoc) []byte {
	type line struct {
		x, y int
		size int
		bold bool
		text string
	}
	period := d.PeriodStart.UTC().Format("Jan 2, 2006") + " to " + d.PeriodEnd.UTC().Format("Jan 2, 2006")
	what := d.PlanName + " plan, billed " + map[string]string{"month": "monthly", "year": "yearly"}[d.Interval]
	issuer := d.Issuer
	if issuer == "" {
		issuer = "Transform"
	}
	lines := []line{
		{56, 780, 22, true, "Invoice"},
		{56, 752, 10, false, issuer},
		{400, 780, 10, true, "Number"}, {470, 780, 10, false, d.Number},
		{400, 764, 10, true, "Date"}, {470, 764, 10, false, d.Issued.UTC().Format("Jan 2, 2006")},
		{400, 748, 10, true, "Status"}, {470, 748, 10, false, strings.ToUpper(d.Status[:1]) + d.Status[1:]},
		{56, 700, 10, true, "Billed to"},
		{56, 684, 10, false, d.OrgName + " (" + d.OrgSlug + ")"},
		{56, 668, 10, false, d.BilledTo},
		{56, 620, 10, true, "Description"}, {330, 620, 10, true, "Period"}, {500, 620, 10, true, "Amount"},
		{56, 600, 10, false, what}, {330, 600, 9, false, period}, {500, 600, 10, false, money(d.AmountCents)},
		{400, 560, 11, true, "Total"}, {500, 560, 11, true, money(d.AmountCents)},
		{56, 80, 8, false, "Amounts are in US dollars. Keep this invoice for your records."},
	}
	var content bytes.Buffer
	content.WriteString("0.85 G 56 612 m 556 612 l S 56 575 m 556 575 l S 0 g\n")
	for _, l := range lines {
		font := "F1"
		if l.bold {
			font = "F2"
		}
		fmt.Fprintf(&content, "BT /%s %d Tf %d %d Td (%s) Tj ET\n", font, l.size, l.x, l.y, pdfText(l.text))
	}
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 842] /Resources << /Font << /F1 4 0 R /F2 5 0 R >> >> /Contents 6 0 R >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica-Bold >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", content.Len(), content.String()),
		fmt.Sprintf("<< /Title (Invoice %s) /Producer (Transform) >>", pdfText(d.Number)),
	}
	var out bytes.Buffer
	out.WriteString("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")
	offsets := make([]int, len(objs))
	for i, o := range objs {
		offsets[i] = out.Len()
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, off := range offsets {
		fmt.Fprintf(&out, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R /Info %d 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, len(objs), xref)
	return out.Bytes()
}

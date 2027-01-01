package results

import (
	"bytes"
	"testing"
)

func TestRenderExportsProduceReadableDocuments(t *testing.T) {
	result := ExamResults{
		ExamTitle: "Mathematics",
		Attempts:  []AttemptResult{{StudentID: "student-1", StudentDisplayName: "Student", Score: "4", MaxScore: "5", Percentage: "80", Rank: 1}},
	}
	xlsx, err := RenderXLSX(result)
	if err != nil || !bytes.HasPrefix(xlsx, []byte("PK")) {
		t.Fatalf("RenderXLSX() error=%v, invalid zip payload", err)
	}
	pdf, err := RenderPDF(result)
	if err != nil || !bytes.HasPrefix(pdf, []byte("%PDF")) {
		t.Fatalf("RenderPDF() error=%v, invalid PDF payload", err)
	}
}

func TestPrintableLabel(t *testing.T) {
	if printableLabel("سارا", "[name in XLSX]") != "[name in XLSX]" || printableLabel("Student B", "") != "Student B" {
		t.Fatal("unexpected printable name")
	}
}

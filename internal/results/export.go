package results

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"

	"github.com/go-pdf/fpdf"
	"github.com/xuri/excelize/v2"
)

// RenderXLSX creates a portable organizer workbook from one immutable result snapshot.
func RenderXLSX(result ExamResults) ([]byte, error) {
	workbook := excelize.NewFile()
	defer func() { _ = workbook.Close() }()
	sheet := workbook.GetSheetName(0)
	headers := []string{"Student ID", "Student name", "Score", "Max score", "Percentage", "Correct", "Wrong", "Unanswered", "Rank"}
	for column, header := range headers {
		cell, _ := excelize.CoordinatesToCellName(column+1, 1)
		if err := workbook.SetCellValue(sheet, cell, header); err != nil {
			return nil, fmt.Errorf("write XLSX header: %w", err)
		}
	}
	for row, attempt := range result.Attempts {
		values := []any{attempt.StudentID, attempt.StudentDisplayName, attempt.Score, attempt.MaxScore, attempt.Percentage, attempt.CorrectCount, attempt.WrongCount, attempt.UnansweredCount, attempt.Rank}
		for column, value := range values {
			cell, _ := excelize.CoordinatesToCellName(column+1, row+2)
			if err := workbook.SetCellValue(sheet, cell, value); err != nil {
				return nil, fmt.Errorf("write XLSX result: %w", err)
			}
		}
	}
	if err := workbook.SetColWidth(sheet, "A", "I", 18); err != nil {
		return nil, fmt.Errorf("size XLSX columns: %w", err)
	}
	var output bytes.Buffer
	if err := workbook.Write(&output); err != nil {
		return nil, fmt.Errorf("encode XLSX: %w", err)
	}
	return output.Bytes(), nil
}

// The built-in Helvetica font cannot shape Persian. Keep identifiers and
// scores readable and direct users to the full Unicode spreadsheet.
func printableLabel(label, fallback string) string {
	if strings.IndexFunc(label, func(r rune) bool { return r > 255 }) >= 0 {
		return fallback
	}
	return strings.Map(func(r rune) rune {
		if r < ' ' {
			return ' '
		}
		return r
	}, label)
}

// RenderPDF creates a compact printable report.
func RenderPDF(result ExamResults) ([]byte, error) {
	document := fpdf.New("P", "mm", "A4", "")
	document.SetTitle("Exam results", false)
	document.AddPage()
	document.SetFont("Helvetica", "B", 16)
	encode := document.UnicodeTranslatorFromDescriptor("")
	document.MultiCell(0, 9, encode(printableLabel(result.ExamTitle, "Exam results - see XLSX for title")), "", "L", false)
	document.SetFont("Helvetica", "", 10)
	document.CellFormat(0, 8, "Student results", "", 1, "L", false, 0, "")
	for _, attempt := range result.Attempts {
		line := fmt.Sprintf("%s | %s | %s/%s | %s%% | rank %s", attempt.StudentID, printableLabel(attempt.StudentDisplayName, "[name in XLSX]"), attempt.Score, attempt.MaxScore, attempt.Percentage, strconv.Itoa(attempt.Rank))
		document.MultiCell(0, 6, encode(line), "", "L", false)
		document.Ln(2)
	}
	var output bytes.Buffer
	if err := document.Output(&output); err != nil {
		return nil, fmt.Errorf("encode PDF: %w", err)
	}
	return output.Bytes(), nil
}

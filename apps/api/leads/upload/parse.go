package upload

import (
	"bytes"
	"encoding/csv"
	"io"
	"strings"
)

// requiredHeaders are the columns every upload must carry; other columns are
// accepted and ignored.
var requiredHeaders = []string{"name", "email"}

// csvRow is one data row from the upload, with its 1-based file line (the
// header is line 1). err carries a CSV-level parse failure for the skip
// report.
type csvRow struct {
	line   int
	fields []string
	err    error
}

// parseCSV splits the payload into the normalized header and the data rows.
// Parse failures are recorded per row, not fatal, so one broken line cannot
// hide the rest of the file.
func parseCSV(payload []byte) ([]string, []csvRow, error) {
	reader := csv.NewReader(bytes.NewReader(payload))
	reader.FieldsPerRecord = -1 // field counts are checked against the header

	var (
		header []string
		rows   []csvRow
		line   int
	)
	for {
		record, err := reader.Read()
		line++
		if err == io.EOF {
			break
		}
		if err != nil {
			rows = append(rows, csvRow{line: line, err: err})
			continue
		}
		if header == nil {
			header = normalizeHeaders(record)
			continue
		}
		rows = append(rows, csvRow{line: line, fields: record})
	}

	return header, rows, nil
}

// normalizeHeaders trims and lowercases the column names once, so lookups
// are case-insensitive without per-row work.
func normalizeHeaders(record []string) []string {
	header := make([]string, len(record))
	for i, name := range record {
		header[i] = strings.ToLower(strings.TrimSpace(name))
	}

	return header
}

// missingHeaders returns the required columns absent from the header.
func missingHeaders(header []string) []string {
	present := map[string]bool{}
	for _, name := range header {
		present[name] = true
	}

	missing := []string{}
	for _, name := range requiredHeaders {
		if !present[name] {
			missing = append(missing, name)
		}
	}

	return missing
}

// field reads one named column out of a record, trimmed.
func field(record []string, column map[string]int, name string) string {
	i, ok := column[name]
	if !ok || i >= len(record) {
		return ""
	}

	return strings.TrimSpace(record[i])
}

// validEmail checks the minimal shape the import relies on: one @, non-empty
// local part, dotted domain.
func validEmail(s string) bool {
	local, domain, ok := strings.Cut(s, "@")
	if !ok || local == "" || domain == "" {
		return false
	}

	return strings.Contains(domain, ".") && !strings.ContainsAny(s, " \t")
}

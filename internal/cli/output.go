package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"unicode"
)

// output writes the API response as one line of JSON with --json, else what
// human writes.
func (e *env) output(raw []byte, human func(io.Writer) error) error {
	if !e.json {
		return human(e.io.Out)
	}
	var line bytes.Buffer
	if err := json.Compact(&line, raw); err != nil {
		return fmt.Errorf("the API response is not JSON: %w", err)
	}
	line.WriteByte('\n')
	_, err := e.io.Out.Write(line.Bytes())
	return err
}

// outputValue is output for a value the CLI built itself.
func (e *env) outputValue(value any, human func(io.Writer) error) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return e.output(raw, human)
}

func decode[T any](raw []byte) (T, error) {
	var value T
	if err := json.Unmarshal(raw, &value); err != nil {
		return value, fmt.Errorf("the API response is not understood: %w", err)
	}
	return value, nil
}

// table writes aligned columns under an upper-case header.
func table(w io.Writer, header []string, rows [][]string) error {
	tw := tabwriter.NewWriter(w, 0, 8, 2, ' ', 0)
	fmt.Fprintln(tw, strings.Join(header, "\t"))
	for _, row := range rows {
		cells := make([]string, len(row))
		for i, cell := range row {
			cells[i] = clean(cell)
		}
		fmt.Fprintln(tw, strings.Join(cells, "\t"))
	}
	return tw.Flush()
}

// clean replaces control characters, so that text from the API, such as the
// subject of a received mail, cannot drive the terminal or break a table.
func clean(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, text)
}

func splitList(list string) []string {
	var items []string
	for _, item := range strings.Split(list, ",") {
		if item = strings.TrimSpace(item); item != "" {
			items = append(items, item)
		}
	}
	return items
}

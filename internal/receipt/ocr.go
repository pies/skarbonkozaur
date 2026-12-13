package receipt

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
)

// Read recognises the text on a photo or screenshot of a receipt with Tesseract, on this computer, and gives its rows.
func Read(image string) ([]string, error) {
	if _, err := exec.LookPath("tesseract"); err != nil {
		return nil, errors.New("tesseract isn't installed (sudo apt install tesseract-ocr tesseract-ocr-pol)")
	}
	// TSV: a row per recognised word, with its box; lines grouped by block, paragraph and line numbers.
	cmd := exec.Command("tesseract", image, "stdout", "-l", "pol", "--psm", "4", "tsv")
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("tesseract: %v %s", err, strings.TrimSpace(errOut.String()))
	}
	return Rows(boxesFromTSV(out.String())), nil
}

// boxesFromTSV makes Tesseract's words into lines: the words of one line joined, with the line's box.
func boxesFromTSV(tsv string) []Box {
	r := csv.NewReader(strings.NewReader(tsv))
	r.Comma = '\t'
	r.LazyQuotes = true
	r.FieldsPerRecord = -1
	records, _ := r.ReadAll()
	type key struct{ block, par, line string }
	byLine := map[key]*Box{}
	var order []key
	for i, f := range records {
		if i == 0 || len(f) < 12 || f[0] != "5" || strings.TrimSpace(f[11]) == "" {
			continue
		}
		left, _ := strconv.Atoi(f[6])
		top, _ := strconv.Atoi(f[7])
		w, _ := strconv.Atoi(f[8])
		h, _ := strconv.Atoi(f[9])
		k := key{f[2], f[3], f[4]}
		b := byLine[k]
		if b == nil {
			b = &Box{Text: f[11], Left: left, Top: top, Right: left + w, Bottom: top + h}
			byLine[k] = b
			order = append(order, k)
			continue
		}
		// A wide gap is a new column: the price, far right of the name.
		gap := left - b.Right
		sep := " "
		if gap > 3*h {
			sep = "  "
		}
		b.Text += sep + f[11]
		b.Left, b.Top = min(b.Left, left), min(b.Top, top)
		b.Right, b.Bottom = max(b.Right, left+w), max(b.Bottom, top+h)
	}
	out := make([]Box, 0, len(order))
	for _, k := range order {
		out = append(out, *byLine[k])
	}
	return out
}

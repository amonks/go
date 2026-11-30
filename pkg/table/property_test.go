package table

import (
	"math"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/clipperhouse/uax29/v2/graphemes"
	"hegel.dev/go/hegel"
)

// cases is a property's own count, n, for one that reaches what it
// guards too rarely in hegel's default hundred: passed only while
// HEGEL_TEST_CASES is unset or empty (the engine reads an empty one as
// unset), so the knob still sets the count either way
// (and -short's ten, which hegel.Test appends last, still wins) —
// specs/app-boilerplate.md § Property tests.
func cases(n int) []hegel.Option {
	if os.Getenv("HEGEL_TEST_CASES") != "" {
		return nil
	}
	return []hegel.Option{hegel.WithTestCases(n)}
}

// The property tests hold the package's terminal-safety and layout
// promises over any text, not just the strings the example tests thought
// of. Uniformly random text almost never contains an escape sequence or
// a byte that isn't UTF-8, so the generator builds text out of the
// fragments the code has to get right — well-formed and broken SGR, the
// escapes a terminal acts on, every kind of line break and control,
// bytes that aren't UTF-8, and characters whose width is not one column
// — between arbitrary characters and bytes.

var fragments = []string{
	// SGR, well-formed and not, and the pieces of one.
	"\x1b[31m", "\x1b[0m", "\x1b[m", "\x1b[8m", "\x1b[1;38;2;253;246;227m", "\x1b[38:5:1m", "\x1b[;m", "\x1b[0;31m",
	"\x1b", "\x1b[", "\x1b[31", "[", "m", "0", ";",
	// Escapes a terminal acts on, those ending in m that are not SGR
	// (a private marker, an intermediate byte) among them.
	"\x1b[2J", "\x1b]52;c;cHduZWQ=\x07", "\x1b]0;title\x1b\\", "\x1bc", "\x1b[?25l",
	"\x1b[>4;2m", "\x1b[?4m", "\x1b[1 m", "\x1b[1$m",
	// An SGR with more parameters than a terminal's parser keeps.
	"\x1b[" + strings.Repeat("1;", 39) + "1m",
	// Line breaks and controls.
	"\r", "\n", "\r\n", "\t", "\x00", "\x07", "\b", "\v", "\f", "\x7f",
	"\u0080", "\u0085", "\u009b", "\u009d", "\u009f", "\u2028", "\u2029",
	// Bytes that aren't UTF-8: a lone C1 byte, continuation and lead
	// bytes out of place, a truncated sequence, an encoded surrogate,
	// and a code point past U+10FFFF.
	"\x9b", "\xff", "\xfe", "\xc0", "\x80", "\xe2\x82", "\xed\xa0\x80", "\xf4\x90\x80\x80",
	// The replacement character itself.
	"\ufffd",
	// Characters whose width is not one column, alone and in clusters.
	"漢", "가", "e\u0301", "\u0301", "☺", "\ufe0f", "☺\ufe0f", "1\ufe0f\u20e3", "👨\u200d👩", "\u200d",
	"🇺", "🇸", "\u0600", "\u00ad", "\u200b", "\U0001f44d\U0001f3fd", "0\U0001f3fb",
	// Plain text.
	"a", "Z", " ", ".", "...",
}

// awkward draws text made of the fragments above, arbitrary characters
// (controls included), and arbitrary bytes.
var awkward = hegel.Map(
	hegel.Lists(hegel.OneOf(
		hegel.SampledFrom(fragments),
		hegel.SampledFrom(fragments),
		hegel.Generator[string](hegel.Characters()),
		hegel.Map(hegel.Binary(1, 3), func(b []byte) string { return string(b) }),
	)).MaxSize(16),
	func(parts []string) string { return strings.Join(parts, "") },
)

// sgrRE matches a well-formed SGR sequence as the package reads one.
var sgrRE = regexp.MustCompile(`\x1b\[[0-9;:]*m`)

// isReset reports whether an SGR sequence ends every style.
func isReset(seq string) bool { return seq == "\x1b[0m" || seq == "\x1b[m" }

// inert reports whether s is text a terminal only prints: valid UTF-8
// with no control character but newline and tab.
func inert(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if r != '\n' && r != '\t' && unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// styleClosed reports whether a line leaves no style set: its last SGR
// sequence, if it has any, is a reset.
func styleClosed(line string) bool {
	seqs := sgrRE.FindAllString(line, -1)
	return len(seqs) == 0 || isReset(seqs[len(seqs)-1])
}

// Printable's output is inert whatever goes in: valid UTF-8 with no
// control but newline and tab. Every CLI printing text it didn't write
// (cc, ci, agents, readmail, logs' TSV) relies on it to keep an escape
// in a title or an error from acting on the terminal.
func TestPrintableOutputIsInert(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		s := hegel.Draw(ht, awkward)
		if out := Printable(s); !inert(out) {
			ht.Fatalf("Printable(%q) = %q, which a terminal would act on", s, out)
		}
	})
}

// Printable is a projection onto inert text: text that is already inert
// comes back unchanged, so a CLI's own output (and text that has been
// through Printable once) reads exactly as written.
func TestPrintableKeepsInertText(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		s := hegel.Draw(ht, awkward)
		out := Printable(s)
		if again := Printable(out); again != out {
			ht.Fatalf("Printable is not idempotent on %q: %q, then %q", s, out, again)
		}
		if inert(s) && out != s {
			ht.Fatalf("Printable(%q) = %q; inert text should pass through", s, out)
		}
	})
}

// printableRule is Printable's doc comment as a byte-at-a-time model: a
// CRLF is a newline, and every other control but newline and tab, and
// every byte that isn't UTF-8, becomes one U+FFFD.
func printableRule(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	var b strings.Builder
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			b.WriteRune(utf8.RuneError)
		case r != '\n' && r != '\t' && unicode.IsControl(r):
			b.WriteRune(utf8.RuneError)
		default:
			b.WriteString(s[i : i+size])
		}
		i += size
	}
	return b.String()
}

// Printable replaces what its doc comment says it does and nothing
// else — one U+FFFD for each byte that isn't UTF-8, as PrintableStyled
// and a table cell replace them — so one string reads the same whichever
// of the package's functions printed it.
func TestPrintableReplacesByteForByte(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		s := hegel.Draw(ht, awkward)
		if got, want := Printable(s), printableRule(s); got != want {
			ht.Fatalf("Printable(%q) = %q, want %q", s, got, want)
		}
	})
}

// PrintableStyled is Printable for text whose styling is kept: where the
// text sets no style there is nothing to keep, and the two agree. ci
// prints a build log's lines through one and its own around them
// through the other.
func TestPrintableStyledWithoutSGRIsPrintable(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		s := hegel.Draw(ht, awkward)
		ht.Assume(!sgrRE.MatchString(s))
		if styled, plain := PrintableStyled(s), Printable(s); styled != plain {
			ht.Fatalf("PrintableStyled(%q) = %q, but Printable = %q", s, styled, plain)
		}
	})
}

// PrintableStyled's output carries no escape but SGR, which only styles
// text, and no line leaves a style set: concealed or recolored text in
// one line of a build log never outlasts it. ci's build-log output
// relies on both.
func TestPrintableStyledOutputIsInert(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		s := hegel.Draw(ht, awkward)
		out := PrintableStyled(s)
		if !inert(sgrRE.ReplaceAllString(out, "")) {
			ht.Fatalf("PrintableStyled(%q) = %q, which carries a control other than SGR", s, out)
		}
		for i, line := range strings.Split(out, "\n") {
			if !styleClosed(line) {
				ht.Fatalf("PrintableStyled(%q) = %q: line %d %q leaves a style set", s, out, i, line)
			}
		}
	})
}

// PrintableStyled keeps the styling that is its reason to exist: every
// well-formed SGR sequence in the input reaches the output in order, and
// the only ones it adds are resets. Applying it twice changes nothing,
// so text that is already safe to print as styled passes through.
func TestPrintableStyledKeepsStyling(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		s := hegel.Draw(ht, awkward)
		out := PrintableStyled(s)
		in, got := sgrRE.FindAllString(s, -1), sgrRE.FindAllString(out, -1)
		j := 0
		for _, seq := range got {
			if j < len(in) && seq == in[j] {
				j++
			} else if seq != sgrReset {
				ht.Fatalf("PrintableStyled(%q) = %q added %q", s, out, seq)
			}
		}
		if j != len(in) {
			ht.Fatalf("PrintableStyled(%q) = %q lost the styling %q", s, out, in[j:])
		}
		if again := PrintableStyled(out); again != out {
			ht.Fatalf("PrintableStyled is not idempotent on %q: %q, then %q", s, out, again)
		}
	})
}

// A truncated cell fits: its display width is at most the width asked
// for, it is a closed cell (no control but SGR, any style it sets reset
// at its end), and truncating it again changes nothing. A CLI sizing a
// column with TruncateCell (ii's titles) relies on the cell not running
// past it. A thousand cases, since the cell that overruns (a variation
// selector widening the character before it) is a narrow corner.
func TestTruncateCellToWidthFits(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		s := hegel.Draw(ht, awkward)
		limit := hegel.Draw(ht, hegel.Integers(-2, 24))
		out := TruncateCellToWidth(s, limit)
		if w := CellWidth(out); w > max(limit, 0) {
			ht.Fatalf("TruncateCellToWidth(%q, %d) = %q, %d columns wide", s, limit, out, w)
		}
		if strings.ContainsAny(out, "\n\t") || !inert(sgrRE.ReplaceAllString(out, "")) {
			ht.Fatalf("TruncateCellToWidth(%q, %d) = %q carries a control", s, limit, out)
		}
		if sgrRE.MatchString(out) && !strings.HasSuffix(out, sgrReset) {
			ht.Fatalf("TruncateCellToWidth(%q, %d) = %q leaves its style set", s, limit, out)
		}
		if again := TruncateCellToWidth(out, limit); again != out {
			ht.Fatalf("TruncateCellToWidth(%q, %d) = %q, then %q", s, limit, out, again)
		}
	}, cases(1000)...)
}

// Truncation only cuts, and only between characters as a reader sees
// them: a cell that fits is the whole cell, and a cell that doesn't is
// the longest start of its visible text that leaves room for the
// ellipsis, ending at a grapheme cluster boundary (never inside a joined
// emoji or between a letter and its accent), followed by the ellipsis
// (or as much of the ellipsis as fits).
func TestTruncateCellToWidthKeepsAPrefix(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		s := hegel.Draw(ht, awkward)
		// A limit up to the cell's own width, so nearly every case cuts.
		limit := 1 + hegel.Draw(ht, hegel.Integers(0, max(CellWidth(s)-1, 0)))
		whole := TruncateCellToWidth(s, 1<<20)
		out := TruncateCellToWidth(s, limit)
		if CellWidth(s) <= limit {
			if out != whole {
				ht.Fatalf("TruncateCellToWidth(%q, %d) = %q; it fits, so it should be %q", s, limit, out, whole)
			}
			return
		}
		visible := sgrRE.ReplaceAllString(out, "")
		if limit <= len(cellEllipsis) {
			if visible != cellEllipsis[:limit] {
				ht.Fatalf("TruncateCellToWidth(%q, %d) = %q, want %q", s, limit, out, cellEllipsis[:limit])
			}
			return
		}
		kept, ok := strings.CutSuffix(visible, cellEllipsis)
		wholeText := sgrRE.ReplaceAllString(whole, "")
		if !ok || !strings.HasPrefix(wholeText, kept) {
			ht.Fatalf("TruncateCellToWidth(%q, %d) = %q is not a prefix of %q and the ellipsis", s, limit, out, whole)
		}
		if !clusterBoundary(wholeText, len(kept)) {
			ht.Fatalf("TruncateCellToWidth(%q, %d) = %q cuts %q inside a character", s, limit, out, whole)
		}
		// And the longest such start: one character more would not fit.
		if next := clusterAt(wholeText, len(kept)); CellWidth(kept+next+cellEllipsis) <= limit {
			ht.Fatalf("TruncateCellToWidth(%q, %d) = %q, but %q fits too", s, limit, out, kept+next+cellEllipsis)
		}
	}, cases(1000)...)
}

// clusterAt is the grapheme cluster that starts n bytes into s, or ""
// at its end.
func clusterAt(s string, n int) string {
	for clusters := graphemes.FromString(s); clusters.Next(); {
		if clusters.Start() == n {
			return clusters.Value()
		}
	}
	return ""
}

// clusterBoundary reports whether the first n bytes of s end between two
// grapheme clusters (or at either end).
func clusterBoundary(s string, n int) bool {
	if n == 0 {
		return true
	}
	for clusters := graphemes.FromString(s); clusters.Next(); {
		if clusters.End() == n {
			return true
		}
	}
	return false
}

// formatModel is the table Format lays out: a line for the headers, if
// any, and one per row; each column as wide as its widest cell, every
// cell padded to it (a missing one is empty, and so is a zero-width one in
// a column of no width), two spaces between columns. Given a width, the
// columns are sized to it by lipglossResize and a cell wider than its
// column is cut to it with a one-column ellipsis.
func formatModel(headers []string, rows [][]string, width int) string {
	var table [][]string
	if len(headers) > 0 {
		table = append(table, headers)
	}
	table = append(table, rows...)
	columns := 0
	for _, row := range table {
		columns = max(columns, len(row))
	}
	cells := make([][]string, len(table))
	for i, row := range table {
		cells[i] = make([]string, columns)
		for j := range row {
			cells[i][j] = TruncateCellToWidth(row[j], 1<<20)
		}
	}
	widths := make([]int, columns)
	padding := make([]int, columns)
	for j := range columns {
		for _, row := range cells {
			widths[j] = max(widths[j], CellWidth(row[j]))
		}
		if j < columns-1 {
			padding[j] = columnPadding
			widths[j] += columnPadding
		}
	}
	if width > 0 && columns > 0 {
		widths = lipglossResize(cells, widths, width)
	}
	var b strings.Builder
	for _, row := range cells {
		for j, cell := range row {
			content := max(widths[j]-padding[j], 0)
			if content == 0 {
				cell = ""
			} else if CellWidth(cell) > content {
				cell = cutCell(cell, content, "…")
			}
			b.WriteString(cell)
			b.WriteString(strings.Repeat(" ", widths[j]-CellWidth(cell)))
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// lipglossResize is the column sizing of lipgloss's table
// (table/resizing.go at the version these tables were laid out by),
// transcribed: a column of no width is fixed; a table narrower than
// width is widened at its narrowest column; a wider one is narrowed at
// its widest while that is at least half the width, then at the column
// furthest above its median cell (the first row left out of the median)
// unless that is the first column, then at its widest.
func lipglossResize(cells [][]string, widths []int, width int) []int {
	colWidths := slices.Clone(widths)
	sum := func() (s int) {
		for _, w := range colWidths {
			s += w
		}
		return s
	}
	if sum() <= width {
		for sum() < width {
			shorterIndex, shorterWidth := 0, math.MaxInt32
			for j, w := range colWidths {
				if w == 0 {
					continue
				}
				if w < shorterWidth {
					shorterWidth, shorterIndex = w, j
				}
			}
			colWidths[shorterIndex]++
		}
		return colWidths
	}
	shrinkBiggest := func(veryBigOnly bool) {
		for sum() > width {
			bigIndex, bigWidth := -math.MaxInt32, -math.MaxInt32
			for j, w := range colWidths {
				if w == 0 {
					continue
				}
				if (!veryBigOnly || w >= width/2) && w > bigWidth {
					bigWidth, bigIndex = w, j
				}
			}
			if bigIndex < 0 || colWidths[bigIndex] == 0 {
				break
			}
			colWidths[bigIndex]--
		}
	}
	median := make([]int, len(colWidths))
	for j := range median {
		var ws []int
		for _, row := range cells[1:] {
			ws = append(ws, CellWidth(row[j]))
		}
		sort.Ints(ws)
		if n := len(ws); n > 0 && n%2 == 0 {
			median[j] = (ws[n/2-1] + ws[n/2]) / 2
		} else if n > 0 {
			median[j] = ws[n/2]
		}
	}
	shrinkBiggest(true)
	for sum() > width {
		biggestDiff, biggestIndex := -math.MaxInt32, -math.MaxInt32
		for j, w := range colWidths {
			if w == 0 {
				continue
			}
			if diff := w - median[j]; diff > 0 && diff > biggestDiff {
				biggestDiff, biggestIndex = diff, j
			}
		}
		if biggestIndex <= 0 || colWidths[biggestIndex] == 0 {
			break
		}
		colWidths[biggestIndex]--
	}
	shrinkBiggest(false)
	return colWidths
}

// drawAnyTable draws a table of any shape: no headers or up to four,
// rows of any length (a short one is padded with empty cells), and in
// every place any text at all. keep, when given, decides which cells may
// be drawn.
func drawAnyTable(ht *hegel.T, keep ...func(string) bool) ([]string, [][]string) {
	cell := func() string {
		c := hegel.Draw(ht, awkward)
		for _, k := range keep {
			ht.Assume(k(c))
		}
		return c
	}
	headers := make([]string, hegel.Draw(ht, hegel.Integers(0, 4)))
	for j := range headers {
		headers[j] = cell()
	}
	rows := make([][]string, hegel.Draw(ht, hegel.Integers(0, 4)))
	for i := range rows {
		rows[i] = make([]string, hegel.Draw(ht, hegel.Integers(0, 4)))
		for j := range rows[i] {
			rows[i][j] = cell()
		}
	}
	return headers, rows
}

// drawTable draws a table of any shape whose every cell stands alone.
func drawTable(ht *hegel.T) ([]string, [][]string) { return drawAnyTable(ht, standsAlone) }

// standsAlone reports whether a cell's text keeps to itself beside the
// spaces that pad it, as no cell's own width can say for one that
// doesn't: a variation selector opening a cell makes the space before it
// a two-column emoji, and a prepended mark (U+0600) closing one swallows
// the space after it.
func standsAlone(cell string) bool {
	v := sgrRE.ReplaceAllString(TruncateCellToWidth(cell, 1<<20), "")
	w := displayWidth(v)
	return displayWidth(" "+v) == w+1 && displayWidth(v+" ") == w+1
}

// Format is the aligned table: every column starts at the same column
// on every line, each cell normalized and closed within its own column,
// a headerless table one line per row; and sized to a terminal, its
// columns sized as lipgloss's table sized them, cells cut to their
// columns. Every CLI listing (ci runs, cc sessions, fs ls) relies on its
// columns lining up whatever the cells hold. The cells are ones that
// stand alone, so Format's own guard against a cell joining its padding
// never fires; were it to, the output would differ from the model.
func TestFormatAlignsColumns(t *testing.T) {
	var width int
	defer OverrideViewportWidth(func() int { return width })()
	hegel.Test(t, func(ht *hegel.T) {
		headers, rows := drawTable(ht)
		width = hegel.Draw(ht, hegel.OneOf(hegel.Just(0), hegel.Integers(1, 60)))
		if got, want := Format(headers, rows), formatModel(headers, rows, width); got != want {
			ht.Fatalf("Format(%q, %q) at width %d =\n%q\nwant\n%q", headers, rows, width, got, want)
		}
	})
}

// Sized to a terminal, every line of Format's output is exactly as wide
// as the terminal — never wider, which would wrap and break every column
// after it — whatever the cells hold, a keycap, a joined emoji, a cell
// opening with a variation selector or closing with a prepended mark
// among them; with a line for the headers, if any, and one per row; and
// no line carries a control other than SGR or leaves a style set for the
// next.
func TestFormatFitsTheViewport(t *testing.T) {
	var width int
	defer OverrideViewportWidth(func() int { return width })()
	hegel.Test(t, func(ht *hegel.T) {
		headers, rows := drawAnyTable(ht)
		width = hegel.Draw(ht, hegel.Integers(1, 60))
		out := Format(headers, rows)
		lines := strings.SplitAfter(out, "\n")
		lines = lines[:len(lines)-1]
		want := len(rows)
		if len(headers) > 0 {
			want++
		}
		if len(lines) != want {
			ht.Fatalf("Format(%q, %q) at width %d made %d lines: %q", headers, rows, width, len(lines), out)
		}
		columns := len(headers)
		for _, row := range rows {
			columns = max(columns, len(row))
		}
		for i, line := range lines {
			line = strings.TrimSuffix(line, "\n")
			if w := displayWidth(line); (columns > 0 && w != width) || (columns == 0 && w != 0) {
				ht.Fatalf("Format(%q, %q) at width %d: line %d %q is %d wide", headers, rows, width, i, line, w)
			}
			if !inert(sgrRE.ReplaceAllString(line, "")) || !styleClosed(line) {
				ht.Fatalf("Format(%q, %q) at width %d: line %d %q carries a control or leaves a style set", headers, rows, width, i, line)
			}
		}
	})
}

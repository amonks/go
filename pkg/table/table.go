// Package table renders aligned, borderless tables for CLI output: no
// borders, automatic terminal width detection, column sizing and cutting
// by one measure of display width (charmbracelet/x/ansi's, ANSI-aware and
// by grapheme cluster), and cell normalization (tabs/newlines → spaces,
// control characters other than SGR styling made visible). It sizes
// columns as lipgloss's table does but lays tables out itself: lipgloss's
// table drops a headerless table's last row, panics on an SGR of more
// than 32 parameters, and cuts cells by a measure of its own that a
// keycap emoji runs past. Printable is the same terminal-safety for text
// a CLI prints outside a table, and PrintableStyled the same again for
// text whose SGR styling is kept.
package table

import (
	"math"
	"os"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
	"github.com/clipperhouse/uax29/v2/graphemes"
	"golang.org/x/term"
)

const cellMaxWidth = 50
const cellEllipsis = "..."
const columnPadding = 2

var viewportWidth = detectViewportWidth
var isTerminal = term.IsTerminal
var getSize = term.GetSize

// ViewportWidth reports the configured viewport width.
func ViewportWidth() int {
	return viewportWidth()
}

// OverrideViewportWidth replaces the viewport width provider.
func OverrideViewportWidth(fn func() int) func() {
	original := viewportWidth
	viewportWidth = fn
	return func() {
		viewportWidth = original
	}
}

// CellWidth reports the display width of a table cell.
func CellWidth(value string) int {
	return displayWidth(normalizeCell(value))
}

// CellMaxWidth reports the default maximum width for table cells.
func CellMaxWidth() int {
	return cellMaxWidth
}

// ColumnPaddingWidth reports the padding between columns.
func ColumnPaddingWidth() int {
	return columnPadding
}

// Builder collects rows and renders a formatted table.
type Builder struct {
	headers []string
	rows    [][]string
}

// NewBuilder returns a builder with preallocated rows.
func NewBuilder(headers []string, capacity int) *Builder {
	return &Builder{headers: headers, rows: make([][]string, 0, capacity)}
}

// AddRow appends a row to the table.
func (b *Builder) AddRow(row []string) {
	b.rows = append(b.rows, row)
}

// String renders the table output.
func (b *Builder) String() string {
	return Format(b.headers, b.rows)
}

// Format renders headers and rows as an aligned table: a line for the
// headers, when there are any, and one for each row; each column as wide
// as its widest cell (by CellWidth), every cell padded to it, and two
// spaces between columns. A row shorter than the others is padded with
// empty cells.
//
// Sized to a terminal, every line is exactly its width. A table that is
// narrower is widened and one that is wider narrowed a column at a time,
// as lipgloss's table sizes its columns (fit), and a cell wider than its
// column is cut to it with a one-column ellipsis ("…"), by the measure
// the column was sized by, so a cut cell never runs past its column.
func Format(headers []string, rows [][]string) string {
	return format(headers, rows, viewportWidth())
}

// FormatOpen is Format with the last column left open: printed whole
// however narrow the terminal, which wraps a line too long for it. It is
// for a column somebody copies out of the table, a link above all, where a
// cut cell is no use. The columns before it are as wide as their widest
// cells.
func FormatOpen(headers []string, rows [][]string) string {
	var table [][]string
	if len(headers) > 0 {
		table = append(table, headers)
	}
	table = append(table, rows...)
	columns := 0
	for _, row := range table {
		columns = max(columns, len(row))
	}
	if columns < 2 {
		return format(headers, rows, 0)
	}
	lead := make([][]string, len(table))
	for i, row := range table {
		lead[i] = row[:min(len(row), columns-1)]
	}
	var b strings.Builder
	for i, line := range strings.SplitAfter(format(nil, lead, 0), "\n") {
		if i == len(table) {
			break
		}
		b.WriteString(strings.TrimSuffix(line, "\n"))
		if len(table[i]) == columns {
			b.WriteString(strings.Repeat(" ", columnPadding))
			b.WriteString(normalizeCell(table[i][columns-1]))
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// format lays a table out for a terminal of width columns, or at its cells'
// own widths when width is 0.
func format(headers []string, rows [][]string, width int) string {
	var table [][]string
	if len(headers) > 0 {
		table = append(table, headers)
	}
	table = append(table, rows...)
	columns := 0
	for _, row := range table {
		columns = max(columns, len(row))
	}
	if columns == 0 {
		return strings.Repeat("\n", len(table))
	}

	cells := make([][]string, len(table))
	widths := make([]int, columns)
	for i, row := range table {
		cells[i] = make([]string, columns)
		for j := range cells[i] {
			if j < len(row) {
				cells[i][j] = normalizeCell(row[j])
			}
			widths[j] = max(widths[j], displayWidth(cells[i][j]))
		}
	}
	// A column's padding is part of its width while the table is fitted
	// to a terminal.
	padding := make([]int, columns)
	for j := range columns - 1 {
		padding[j] = columnPadding
		widths[j] += columnPadding
	}
	if width > 0 {
		fit(widths, medians(cells), width)
	}

	var b strings.Builder
	for _, row := range cells {
		var line strings.Builder
		for j, cell := range row {
			switch content := max(widths[j]-padding[j], 0); {
			case content == 0:
				// Not even a zero-width character: one opening a
				// column would join the padding before it.
				cell = ""
			case displayWidth(cell) > content:
				cell = cutCell(cell, content, columnEllipsis)
			}
			line.WriteString(cell)
			line.WriteString(strings.Repeat(" ", widths[j]-displayWidth(cell)))
		}
		out := line.String()
		if width > 0 {
			out = fitLine(out, width)
		}
		b.WriteString(out)
		b.WriteByte('\n')
	}
	return b.String()
}

// columnEllipsis ends a cell Format cuts to its column: one column wide,
// where TruncateCell's "..." is three.
const columnEllipsis = "…"

// fitLine makes a line exactly width columns wide. Measured cell by cell
// it is; measured whole it can differ where a cell's text joins the
// padding beside it — a variation selector opening a cell makes the
// space before it a two-column emoji, a prepended mark (U+0600) closing
// one swallows the space after it — and then the terminal's edge cuts
// it, or spaces fill it out.
func fitLine(line string, width int) string {
	if displayWidth(line) > width {
		line = truncateVisible(line, width)
		if seqs := sgrSeq.FindAllString(line, -1); len(seqs) > 0 && !endsStyles(seqs[len(seqs)-1]) {
			line += sgrReset
		}
	}
	// A prepended mark at the end swallows the first space added.
	for range 2 {
		if short := width - displayWidth(line); short > 0 {
			line += strings.Repeat(" ", short)
		}
	}
	return line
}

// sgrSeq matches a well-formed SGR sequence, as sgrLen reads one.
var sgrSeq = regexp.MustCompile(`\x1b\[[0-9;:]*m`)

// endsStyles reports whether an SGR sequence ends every style.
func endsStyles(seq string) bool { return seq == sgrReset || seq == "\x1b[m" }

// medians are each column's median cell width, over the rows after the
// first, which lipgloss's table leaves out of it (the header, or a
// headerless table's first row).
func medians(cells [][]string) []int {
	out := make([]int, len(cells[0]))
	for j := range out {
		var ws []int
		for _, row := range cells[1:] {
			ws = append(ws, displayWidth(row[j]))
		}
		slices.Sort(ws)
		switch n := len(ws); {
		case n == 0:
		case n%2 == 0:
			out[j] = (ws[n/2-1] + ws[n/2]) / 2
		default:
			out[j] = ws[n/2]
		}
	}
	return out
}

// fit widens or narrows the column widths, one column at a time, until
// they sum to width, as lipgloss's table resizes its columns — the rule
// this package's tables were laid out by before it laid them out itself,
// kept so a table prints as it did. An empty column is never resized. A
// table is widened at its narrowest column (the first of equals). It is
// narrowed first at its widest column while that is at least half the
// width; then at the column furthest above its median cell, while that
// is not the first column; then at its widest.
func fit(widths, medians []int, width int) {
	total := 0
	for _, w := range widths {
		total += w
	}
	for total < width {
		j, narrowest := 0, math.MaxInt
		for k, w := range widths {
			if w != 0 && w < narrowest {
				j, narrowest = k, w
			}
		}
		widths[j]++
		total++
	}
	narrowWidest := func(veryWideOnly bool) {
		for total > width {
			j, widest := -1, math.MinInt
			for k, w := range widths {
				if w != 0 && w > widest && (!veryWideOnly || w >= width/2) {
					j, widest = k, w
				}
			}
			if j < 0 {
				return
			}
			widths[j]--
			total--
		}
	}
	narrowWidest(true)
	for total > width {
		j, furthest := -1, 0
		for k, w := range widths {
			if diff := w - medians[k]; w != 0 && diff > 0 && diff > furthest {
				j, furthest = k, diff
			}
		}
		if j <= 0 {
			break
		}
		widths[j]--
		total--
	}
	narrowWidest(false)
}

// cutCell is cell cut to max columns, between characters, ending in
// tail, with the styling the cut passed over kept — the bytes lipgloss's
// table wrote for a cell it cut, by the measure every width here is in.
func cutCell(cell string, max int, tail string) string {
	if displayWidth(cell) <= max {
		return cell
	}
	if max < displayWidth(tail) {
		return ""
	}
	kept := truncateVisible(cell, max-displayWidth(tail))
	styling := strings.Join(sgrSeq.FindAllString(cell[len(kept):], -1), "")
	return normalizeCell(kept + tail + styling)
}

// TruncateCell limits cell width while preserving visible characters.
func TruncateCell(value string) string {
	return TruncateCellToWidth(value, cellMaxWidth)
}

// TruncateCellToWidth limits cell width while preserving visible characters.
func TruncateCellToWidth(value string, max int) string {
	value = normalizeCell(value)
	if max <= 0 {
		return ""
	}
	if displayWidth(value) <= max {
		return value
	}

	ellipsisWidth := displayWidth(cellEllipsis)
	if max <= ellipsisWidth {
		return truncateVisible(cellEllipsis, max)
	}

	// The longest start of the cell, cut between characters, that leaves
	// room for the ellipsis. Its clusters are measured as displayWidth
	// measures the whole, and a dot of the ellipsis can only join the
	// last of them narrower (a prepended mark), so the cell fits.
	// Normalized again so a style the cut dropped the reset of is closed.
	return normalizeCell(truncateVisible(value, max-ellipsisWidth) + cellEllipsis)
}

func displayWidth(value string) int {
	return ansi.StringWidth(stripANSICodes(value))
}

// normalizeCell makes a cell one line that is safe to print. A cell is
// often text the caller did not write, so its controls are made visible
// as Printable's are — with one exception, the styling the package's
// ANSI-aware sizing exists for: a well-formed SGR sequence (ESC [
// params m), which a caller uses to color part of a cell, survives.
// SGR only styles text, and a cell that sets any is closed with a reset,
// so whatever the cell's text says about its style ends with the cell.
func normalizeCell(value string) string {
	value = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ", "\t", " ").Replace(value)
	var b strings.Builder
	styled := false
	for i := 0; i < len(value); {
		if n := sgrLen(value[i:]); n > 0 {
			b.WriteString(value[i : i+n])
			styled = true
			i += n
			continue
		}
		r, size := utf8.DecodeRuneInString(value[i:])
		if (r == utf8.RuneError && size == 1) || unicode.IsControl(r) {
			b.WriteRune(utf8.RuneError)
		} else {
			b.WriteString(value[i : i+size])
		}
		i += size
	}
	out := b.String()
	if styled && !strings.HasSuffix(out, sgrReset) {
		out += sgrReset
	}
	return out
}

// sgrReset ends every style a cell set.
const sgrReset = "\x1b[0m"

// sgrLen is the length of the SGR sequence s begins with — ESC [, then
// digits and separators, then m — or 0 when s begins with anything else.
func sgrLen(s string) int {
	if len(s) < 3 || s[0] != '\x1b' || s[1] != '[' {
		return 0
	}
	for i := 2; i < len(s); i++ {
		switch c := s[i]; {
		case c == 'm':
			return i + 1
		case c >= '0' && c <= '9', c == ';', c == ':':
		default:
			return 0
		}
	}
	return 0
}

// Printable makes text safe to write to a terminal. A CLI's output is
// mostly text it did not write — a prompt, a title, an email's subject,
// an error a server returned — and a terminal acts on the controls in
// it: an escape sequence can set the clipboard (OSC 52), retitle the
// window, or repaint the screen into something it isn't. Every C0
// control but newline and tab, DEL, every C1 control, and every byte
// that isn't UTF-8 (a lone 0x9b is CSI to a terminal reading 8-bit
// controls) becomes U+FFFD, which shows that something was there
// without doing it. A CRLF is a newline; a lone CR, which returns to the
// start of the line to write over it, is replaced like the rest.
func Printable(s string) string {
	clean := true
	for _, r := range s {
		if r == utf8.RuneError || (r != '\n' && r != '\t' && unicode.IsControl(r)) {
			clean = false
			break
		}
	}
	if clean {
		return s
	}
	// strings.Map hands the mapping each byte that isn't UTF-8 as its
	// own RuneError and writes U+FFFD for it: one per byte, as
	// PrintableStyled and a cell replace them, where strings.ToValidUTF8
	// would write one for a whole run.
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && unicode.IsControl(r) {
			return '\ufffd'
		}
		return r
	}, s)
}

// PrintableStyled is Printable for text whose styling is the point — a
// build log a task runner colored — and which is still text the CLI did
// not write. A well-formed SGR sequence survives, since SGR only styles
// text; every other control is replaced as Printable replaces it. A line
// that leaves a style set is closed with a reset before its newline, as
// a cell is at its end, so nothing one line says about style (concealed
// text, say) outlasts it. Text that sets nothing comes back unchanged.
func PrintableStyled(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	var b strings.Builder
	styled := false
	for i := 0; i < len(s); {
		if n := sgrLen(s[i:]); n > 0 {
			seq := s[i : i+n]
			b.WriteString(seq)
			styled = seq != "\x1b[m" && seq != sgrReset
			i += n
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == '\n':
			if styled {
				b.WriteString(sgrReset)
				styled = false
			}
			b.WriteByte('\n')
		case r == '\t':
			b.WriteByte('\t')
		case (r == utf8.RuneError && size == 1) || unicode.IsControl(r):
			b.WriteRune(utf8.RuneError)
		default:
			b.WriteString(s[i : i+size])
		}
		i += size
	}
	if styled {
		b.WriteString(sgrReset)
	}
	return b.String()
}

// truncateVisible keeps the longest start of a normalized cell whose
// visible text fits max columns, cut only between grapheme clusters —
// never inside a joined emoji or a letter and its accent — with the
// styling that comes before the cut.
func truncateVisible(value string, max int) string {
	if max < 0 {
		return ""
	}
	// The visible text, and where each of its bytes sits in value: a
	// cluster can span a style change, so the cut is found in the text
	// a reader sees and made in value.
	var visible strings.Builder
	var at []int
	for i := 0; i < len(value); {
		if n := sgrLen(value[i:]); n > 0 {
			i += n
			continue
		}
		visible.WriteByte(value[i])
		at = append(at, i)
		i++
	}
	text := visible.String()
	cut, width := 0, 0
	for clusters := graphemes.FromString(text); clusters.Next(); {
		w := ansi.StringWidth(clusters.Value())
		if width+w > max {
			break
		}
		width += w
		cut = clusters.End()
	}
	if cut == len(text) {
		return value
	}
	return value[:at[cut]]
}

func stripANSICodes(input string) string {
	var builder strings.Builder
	inEscape := false
	for i := 0; i < len(input); i++ {
		char := input[i]
		if inEscape {
			if char == 'm' {
				inEscape = false
			}
			continue
		}
		if char == '\x1b' {
			inEscape = true
			continue
		}
		builder.WriteByte(char)
	}
	return builder.String()
}

func detectViewportWidth() int {
	if width := detectTerminalWidth(os.Stdout.Fd()); width > 0 {
		return width
	}
	return detectTerminalWidth(os.Stderr.Fd())
}

func detectTerminalWidth(fd uintptr) int {
	if !isTerminal(int(fd)) {
		return 0
	}
	width, _, err := getSize(int(fd))
	if err != nil || width <= 0 {
		return 0
	}
	return width
}

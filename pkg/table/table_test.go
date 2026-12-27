package table

import (
	"os"
	"strings"
	"testing"
)

func TestTruncateCellCountsRunes(t *testing.T) {
	value := strings.Repeat("a", cellMaxWidth-1) + "\u00e9"

	got := TruncateCell(value)

	if got != value {
		t.Fatalf("expected value to remain untruncated, got %q", got)
	}
}

func TestTruncateCellNormalizesLineBreaks(t *testing.T) {
	value := "Hello\nWorld\r\nAgain\tTab"

	got := TruncateCell(value)

	if got != "Hello World Again Tab" {
		t.Fatalf("expected line breaks to normalize, got %q", got)
	}
}

func TestTruncateCellIgnoresANSICodes(t *testing.T) {
	value := "\x1b[1m\x1b[36m" + strings.Repeat("a", cellMaxWidth) + "\x1b[0m"

	got := TruncateCell(value)

	if got != value {
		t.Fatalf("expected value to remain untruncated, got %q", got)
	}
}

// A cell is data, often somebody else's: every control in it but SGR
// styling is shown as a replacement character, never sent to the
// terminal, and counts as one column; a style the cell sets ends with
// the cell.
func TestCellsCarryNoControlSequences(t *testing.T) {
	value := "\x1b]52;c;cHduZWQ=\x07\x1b[1m" + strings.Repeat("a", cellMaxWidth-6) + "\u009b2J\x7f"

	got := TruncateCell(value)

	if strings.ContainsAny(got, "\x07\x7f\u009b") || strings.Contains(got, "\x1b]") {
		t.Fatalf("control characters reached the cell: %q", got)
	}
	if !strings.HasSuffix(got, cellEllipsis+"\x1b[0m") || CellWidth(got) != cellMaxWidth {
		t.Fatalf("cell = %q (width %d), want it truncated to %d and its style closed", got, CellWidth(got), cellMaxWidth)
	}
	out := Format([]string{"COL", "NEXT"}, [][]string{{"\x1b[8mhidden\x1b[2J", "shown"}})
	if strings.Contains(out, "\x1b[2J") {
		t.Fatalf("Format passed an erase through: %q", out)
	}
	if !strings.Contains(out, "\x1b[8mhidden\ufffd[2J\x1b[0m") {
		t.Fatalf("Format should keep the cell's style and close it within the cell: %q", out)
	}
}

// Printable keeps what multi-line text needs and nothing a terminal
// would act on: C0 controls but newline and tab, DEL, the C1 controls,
// and bytes that aren't UTF-8 (a lone 0x9b is CSI to an 8-bit
// terminal) become U+FFFD, one for each byte as PrintableStyled and a
// cell replace them; a CRLF is a newline.
func TestPrintable(t *testing.T) {
	for in, want := range map[string]string{
		"plain text":               "plain text",
		"two\nlines\tand a tab":    "two\nlines\tand a tab",
		"windows\r\nline":          "windows\nline",
		"over\rwrite":              "over\ufffdwrite",
		"\x1b]52;c;cHduZWQ=\x07":   "\ufffd]52;c;cHduZWQ=\ufffd",
		"\x1b[2J\x00\x7f":          "\ufffd[2J\ufffd\ufffd",
		"c1 \u009b31m and \u0085":  "c1 \ufffd31m and \ufffd",
		"raw \x9b byte":            "raw \ufffd byte",
		"cut short \xe2\x82":       "cut short \ufffd\ufffd",
		"a run \xff\xfe\x80":       "a run \ufffd\ufffd\ufffd",
		"unicode stays: café ✓ 漢字": "unicode stays: café ✓ 漢字",
	} {
		if got := Printable(in); got != want {
			t.Errorf("Printable(%q) = %q, want %q", in, got, want)
		}
	}
}

// PrintableStyled is Printable for text whose styling is the point, a
// build log a task runner colored: a well-formed SGR sequence survives,
// every other control is replaced as Printable replaces it, and a line
// that leaves a style set is closed with a reset, so nothing one line
// says about style outlasts it.
func TestPrintableStyled(t *testing.T) {
	for in, want := range map[string]string{
		"plain text":            "plain text",
		"two\nlines\tand a tab": "two\nlines\tand a tab",
		"windows\r\nline":       "windows\nline",
		"\x1b[3;38;2;253;246;227mstarting\x1b[m\nexit ok": "\x1b[3;38;2;253;246;227mstarting\x1b[m\nexit ok",
		"\x1b[31mred\nplain":                              "\x1b[31mred\x1b[0m\nplain",
		"\x1b[8mhidden":                                   "\x1b[8mhidden\x1b[0m",
		"\x1b[1mbold\x1b[0m":                              "\x1b[1mbold\x1b[0m",
		"\x1b]52;c;cHduZWQ=\x07":                          "\ufffd]52;c;cHduZWQ=\ufffd",
		"\x1b[2J\x00\x7f":                                 "\ufffd[2J\ufffd\ufffd",
		"c1 \u009b31m and \u0085":                         "c1 \ufffd31m and \ufffd",
		"raw \x9b byte":                                   "raw \ufffd byte",
		"over\rwrite":                                     "over\ufffdwrite",
		"unicode stays: café ✓ 漢字":                        "unicode stays: café ✓ 漢字",
	} {
		if got := PrintableStyled(in); got != want {
			t.Errorf("PrintableStyled(%q) = %q, want %q", in, got, want)
		}
	}
}

// A cut cell fits its width measured whole, and is cut between
// characters as a reader sees them: a variation selector makes ☺ two
// columns though each of its runes alone is narrower, and a joined emoji
// or a letter with its accent is kept whole or not at all.
func TestTruncateCellToWidthMeasuresClusters(t *testing.T) {
	for _, c := range []struct {
		in    string
		width int
		want  string
	}{
		{"☺\ufe0f☺\ufe0f☺\ufe0f", 5, "☺\ufe0f..."},
		{"☺\ufe0f\x1b[31", 4, "..."},
		// A joined emoji is one character: it is kept whole or not at
		// all, never cut after its joiner.
		{"👨\u200d👩abcd", 5, "👨\u200d👩..."},
		{"e\u0301e\u0301e\u0301e\u0301e\u0301e\u0301", 5, "e\u0301e\u0301..."},
	} {
		got := TruncateCellToWidth(c.in, c.width)
		if got != c.want || CellWidth(got) > c.width {
			t.Errorf("TruncateCellToWidth(%q, %d) = %q (width %d), want %q", c.in, c.width, got, CellWidth(got), c.want)
		}
	}
}

// A table is a line for the headers, if there are any, and one per row,
// whatever the shape: a headerless table prints every row, an empty cell
// is an empty line's worth of column, and a short row is padded with
// empty cells.
func TestFormatPrintsEveryRow(t *testing.T) {
	defer OverrideViewportWidth(func() int { return 0 })()
	for _, c := range []struct {
		headers []string
		rows    [][]string
		want    string
	}{
		{nil, [][]string{{"r1", "y"}, {"r2", "z"}, {"r3", "z"}}, "r1  y\nr2  z\nr3  z\n"},
		{[]string{""}, [][]string{{""}}, "\n\n"},
		{[]string{"A", "B"}, [][]string{{"x"}, {"yy", "zzz", "w"}}, "A   B     \nx         \nyy  zzz  w\n"},
		{[]string{"A"}, nil, "A\n"},
		{nil, nil, ""},
	} {
		if got := Format(c.headers, c.rows); got != c.want {
			t.Errorf("Format(%q, %q) = %q, want %q", c.headers, c.rows, got, c.want)
		}
	}
}

// Sized to a terminal, a table is widened and narrowed column by column
// as lipgloss's table did when it laid these out — its byte-for-byte
// output for this cc-shaped listing, wider than the table and narrower,
// cut cells ending in a one-column ellipsis.
func TestFormatSizesColumnsAsItAlwaysHas(t *testing.T) {
	headers := []string{"STATE", "UPDATED", "BRANCH", "MODEL", "SCHEDULE", "ID", "TITLE"}
	rows := [][]string{
		{"running", "2m ago", "main", "opus", "-", "a1b2c3d4e5f6", "table: Printable and PrintableStyled"},
		{"idle", "1h ago", "feature/x", "sonnet", "daily", "0f9e8d7c6b5a", "frontmatter: quote keys"},
	}
	width := 0
	defer OverrideViewportWidth(func() int { return width })()
	for _, c := range []struct {
		width int
		want  string
	}{
		{120, "STATE         UPDATED       BRANCH        MODEL         SCHEDULE      ID            TITLE                               \nrunning       2m ago        main          opus          -             a1b2c3d4e5f6  table: Printable and PrintableStyled\nidle          1h ago        feature/x     sonnet        daily         0f9e8d7c6b5a  frontmatter: quote keys             \n"},
		{60, "STATE    UPDATED  BRANCH   MODEL   SCHE…  ID       TITLE    \nrunning  2m ago   main     opus    -      a1b2c3…  table: P…\nidle     1h ago   featur…  sonnet  daily  0f9e8d…  frontmat…\n"},
		{40, "ST…  UP…  BRA…  MOD…  SCH…  ID    TITLE \nru…  2m…  main  opus  -     a1b…  table…\nid…  1h…  fea…  son…  dai…  0f9…  front…\n"},
	} {
		width = c.width
		if got := Format(headers, rows); got != c.want {
			t.Errorf("at width %d:\n%q\nwant\n%q", c.width, got, c.want)
		}
	}
}

// A cell can join the padding beside it — a variation selector opening
// it makes the space before it a two-column emoji, a prepended mark
// closing it swallows the space after — which no cell's own width says;
// sized to a terminal, each line is still exactly its width, cut at the
// edge or filled out, and a style is closed only where one is left set,
// beside styled neighbours too. A zero-width cell in a column of no width
// is dropped rather than left to join the padding before it.
func TestFormatFillsLinesAroundJoiningCells(t *testing.T) {
	width := 0
	defer OverrideViewportWidth(func() int { return width })()
	for _, cells := range [][]string{
		{"a", "b", "\ufe0f"},
		{"\x1b[31ma\x1b[0m", "\ufe0f"},
		{"\x1b[31ma\x1b[0m", "\ufe0fb"},
		{"\ufe0fa", "\x1b[1mb\x1b[0m"},
		{"x\u0600", "b"},
		{"\x1b[1mx\u0600\x1b[0m", "\x1b[31mb\x1b[0m"},
	} {
		for width = 1; width <= 8; width++ {
			out := Format(cells, [][]string{cells})
			for line := range strings.SplitSeq(strings.TrimSuffix(out, "\n"), "\n") {
				if w := displayWidth(line); w != width {
					t.Errorf("%q at width %d: line %q is %d wide", cells, width, line, w)
				}
				styled := false
				for _, seq := range sgrSeq.FindAllString(line, -1) {
					if endsStyles(seq) && !styled {
						t.Errorf("%q at width %d: line %q closes a style nothing set", cells, width, line)
					}
					styled = !endsStyles(seq)
				}
				if styled {
					t.Errorf("%q at width %d: line %q leaves a style set", cells, width, line)
				}
			}
		}
	}
	width = 2
	if got := Format([]string{"\x1b[31ma\x1b[0m", "\ufe0f"}, nil); got != "  \n" {
		t.Errorf("a zero-width cell in a column of no width: %q", got)
	}
}

// Sized to a terminal, a cell is cut by the measure its column is sized
// by, so a keycap emoji never runs a line past the terminal.
func TestFormatCutsCellsToTheirColumns(t *testing.T) {
	width := 0
	defer OverrideViewportWidth(func() int { return width })()
	for _, width = range []int{2, 3, 4, 8} {
		out := Format([]string{"ID"}, [][]string{{"1\ufe0f\u20e3a"}, {"1\ufe0f\u20e3 first fix the build"}})
		for line := range strings.SplitSeq(strings.TrimSuffix(out, "\n"), "\n") {
			if w := displayWidth(line); w != width {
				t.Errorf("at width %d, line %q is %d wide in %q", width, line, w, out)
			}
		}
	}
}

func TestFormatNormalizesLineBreaks(t *testing.T) {
	headers := []string{"COL"}
	rows := [][]string{{"Hello\nWorld\r\nAgain\tTab"}}

	got := Format(headers, rows)

	expected := "COL                  \nHello World Again Tab\n"
	if got != expected {
		t.Fatalf("expected normalized table output, got %q", got)
	}
}

func TestFormatUsesViewportWidth(t *testing.T) {
	t.Cleanup(OverrideViewportWidth(func() int { return 10 }))

	headers := []string{"COL1", "COL2"}
	rows := [][]string{{"A", "B"}}

	got := Format(headers, rows)

	lines := strings.SplitSeq(strings.TrimSuffix(got, "\n"), "\n")
	for line := range lines {
		if width := displayWidth(line); width != 10 {
			t.Fatalf("expected table width 10, got %d in %q", width, line)
		}
	}
}

// An open last column is printed whole at any width, unpadded, after
// columns as wide as their cells; a row that has none ends at its own.
func TestFormatOpenKeepsItsLastColumn(t *testing.T) {
	width := 0
	defer OverrideViewportWidth(func() int { return width })()
	const link = "https://example.com/notes/2026/a-title-longer-than-its-column.md"
	want := "BY   PATH\nann  " + link + "\nbo   a b\nsam\n"
	for _, width = range []int{0, 5, 20, 200} {
		if got := FormatOpen([]string{"BY", "PATH"}, [][]string{{"ann", link}, {"bo", "a\nb"}, {"sam"}}); got != want {
			t.Errorf("at width %d:\n%q\nwant\n%q", width, got, want)
		}
	}
	if got := FormatOpen(nil, [][]string{{link}}); got != link+"\n" {
		t.Errorf("one column: %q", got)
	}
}

func TestFormatDoesNotWrapRows(t *testing.T) {
	t.Cleanup(OverrideViewportWidth(func() int { return 10 }))

	headers := []string{"COL"}
	rows := [][]string{{"ABCDEFGHIJK"}}

	got := Format(headers, rows)
	lines := strings.Split(strings.TrimSuffix(got, "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected header and row only, got %d lines in %q", len(lines), got)
	}
	if width := displayWidth(lines[1]); width != 10 {
		t.Fatalf("expected row width 10, got %d in %q", width, lines[1])
	}
}

func TestDetectViewportWidth(t *testing.T) {
	stdoutFD := int(os.Stdout.Fd())
	stderrFD := int(os.Stderr.Fd())

	for _, tc := range []struct {
		name              string
		stdoutIsTerminal  bool
		wantFD            int
		wantStderrChecked bool
		wantWidth         int
	}{
		{
			name:              "uses stdout",
			stdoutIsTerminal:  true,
			wantFD:            stdoutFD,
			wantStderrChecked: false,
			wantWidth:         90,
		},
		{
			name:              "falls back to stderr",
			stdoutIsTerminal:  false,
			wantFD:            stderrFD,
			wantStderrChecked: true,
			wantWidth:         78,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			originalIsTerminal := isTerminal
			originalGetSize := getSize
			t.Cleanup(func() {
				isTerminal = originalIsTerminal
				getSize = originalGetSize
			})

			stdoutChecked := false
			stderrChecked := false
			isTerminal = func(fd int) bool {
				switch fd {
				case stdoutFD:
					stdoutChecked = true
					return tc.stdoutIsTerminal
				case stderrFD:
					stderrChecked = true
					return true
				default:
					return false
				}
			}
			getSize = func(fd int) (int, int, error) {
				if fd != tc.wantFD {
					t.Fatalf("expected fd %d, got %d", tc.wantFD, fd)
				}
				return tc.wantWidth, 0, nil
			}

			width := detectViewportWidth()
			if !stdoutChecked {
				t.Fatalf("expected stdout to be checked")
			}
			if stderrChecked != tc.wantStderrChecked {
				t.Fatalf("stderrChecked = %v, want %v", stderrChecked, tc.wantStderrChecked)
			}
			if width != tc.wantWidth {
				t.Fatalf("expected width %d, got %d", tc.wantWidth, width)
			}
		})
	}
}

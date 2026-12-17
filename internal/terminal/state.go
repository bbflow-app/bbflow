// Package terminal owns the headless terminal and renders ANSI for display only. Store
// original PTY bytes in the archive. Do not put them in the client render queue.
package terminal

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"unicode"

	"bbflow/internal/history"
	"bbflow/internal/protocol"
	xterm "github.com/eugenioenko/xterm-go"
)

const (
	// historyCells limits the normal-buffer history of a terminal to about this number of
	// cells. The emulator allocates all cells of a row, also blank cells. Thus rows ×
	// columns sets its memory, not the length of the text. A narrow terminal wraps text
	// into more rows, so it keeps more rows.
	historyCells = 1_000_000
	// minScrollbackRows keeps the 10,000 rows of earlier releases at every width.
	minScrollbackRows = 10_000
	// MaxScrollbackRows limits the fixed cost of each row in a very narrow terminal.
	MaxScrollbackRows = 50_000
	// widenCells limits the cells that a resize to more columns allocates. xterm-go widens
	// all history rows before it joins wrapped rows. This is the largest steady state:
	// minScrollbackRows rows at 512 columns.
	widenCells = minScrollbackRows * 512
	// historyBudget limits the rendered history rows that a view keeps. Rows with many
	// styles can be large. The budget bounds memory, saved screens, and frames.
	historyBudget = 8 << 20
	// frameLimit keeps a frame below 16 MiB even with base64 encoding in ProtoJSON.
	frameLimit = 11 << 20
	// cacheCompactRows and cacheCompactBytes bound the dropped prefix that a historyCache
	// backing array retains before dropTo copies the remaining rows into a new slice.
	cacheCompactRows  = 512
	cacheCompactBytes = 1 << 20
)

func ValidSize(size protocol.Size) bool {
	return size.Cols >= 2 && size.Cols <= 512 && size.Rows >= 1 && size.Rows <= 256
}

// ScrollbackRows returns the number of normal-buffer history rows that a terminal or a
// view of this width keeps. The browser client uses the same function.
func ScrollbackRows(cols int) int {
	return min(MaxScrollbackRows, max(minScrollbackRows, historyCells/cols))
}

// State requires the owning session's lock. It generates responses even without a
// client. Replay callers discard these responses and write no input.
type State struct {
	term      *xterm.Terminal
	lines     *xterm.CircularList[*xterm.BufferLine]
	trim      int64
	epoch     int64
	responses []byte
	history   historyCache
	shown     shown
	mark      shown // What a view showed at the latest Mark call.
	rows      rowLog
}

// shown is a copy of what a view shows after the latest event that ApplyChange compared:
// the cells of the screen and the range of rows in history. Apply makes the copy out of
// date, so ApplyChange copies the screen again before its event. Mark keeps a second
// copy in the same form.
type shown struct {
	current    bool
	buffer     *xterm.Buffer
	epoch      int64
	first, end int64 // The rows in the history of the normal buffer, see historyRows.
	rows       []*xterm.BufferLine
	a, b       *xterm.CellData // Reused for each comparison.
	// empty stays empty. LoadCell keeps it for a cell without extended attributes, so a
	// comparison does not allocate.
	empty *xterm.ExtendedAttrs
}

// historyCache keeps rendered history rows for one width. Row numbers count from the
// start of the buffer. They stay stable when the emulator trims old rows. A new epoch or
// width discards the rows. Views share capped sub-slices of rows, so dropTo never clears
// elements in place.
type historyCache struct {
	cols         int
	epoch        int64
	first        int64
	gen          uint64
	rows         []string
	bytes        int
	droppedRows  int
	droppedBytes int
}

var nextCacheGen atomic.Uint64

func (c *historyCache) end() int64 { return c.first + int64(len(c.rows)) }

func (c *historyCache) reset(cols int, epoch, first int64) {
	*c = historyCache{cols: cols, epoch: epoch, first: first, gen: nextCacheGen.Add(1)}
}

func (c *historyCache) dropTo(first int64) {
	dropped := 0
	droppedCost := 0
	for dropped < len(c.rows) && c.first < first {
		cost := rowCost(c.rows[dropped])
		c.bytes -= cost
		droppedCost += cost
		dropped++
		c.first++
	}
	if dropped > 0 {
		if dropped == len(c.rows) {
			// Release the backing array when no live rows remain.
			c.rows = nil
			c.droppedRows = 0
			c.droppedBytes = 0
		} else {
			c.rows = c.rows[dropped:]
			c.droppedRows += dropped
			c.droppedBytes += droppedCost
			// Copy the live tail when the discarded prefix grows large, so the garbage
			// collector can reclaim old strings once no View references the old array.
			if c.droppedRows >= max(len(c.rows), cacheCompactRows) || c.droppedBytes >= cacheCompactBytes {
				fresh := make([]string, len(c.rows))
				copy(fresh, c.rows)
				c.rows = fresh
				c.droppedRows = 0
				c.droppedBytes = 0
			}
		}
	}
	c.first = max(c.first, first)
}

func (c *historyCache) add(row string) {
	oldCap := cap(c.rows)
	c.rows = append(c.rows, row)
	if cap(c.rows) != oldCap {
		// Append allocated a new backing array, so no dropped prefix remains attached.
		c.droppedRows = 0
		c.droppedBytes = 0
	}
	c.bytes += rowCost(row)
}

// rowCost includes the line break that a full frame writes after a history row.
func rowCost(row string) int { return len(row) + 2 }

func New(size protocol.Size) *State {
	s := &State{}
	s.reset(size)
	return s
}

// reset starts a blank emulator. The OnData handler holds s, so reset a State in place.
// Do not copy a State.
func (s *State) reset(size protocol.Size) {
	// The emulator allows the largest limit. limitHistory applies the limit of the width.
	s.term = xterm.New(xterm.WithCols(int(size.Cols)), xterm.WithRows(int(size.Rows)), xterm.WithScrollback(MaxScrollbackRows))
	// The display clients do not encode Kitty extended keyboard events. Do not advertise
	// that optional protocol to applications in this terminal.
	s.term.RegisterCsiHandler(xterm.FunctionIdentifier{Prefix: '?', Final: 'u'}, func(*xterm.Params) bool { return true })
	s.term.OnData(func(data string) { s.responses = append(s.responses, data...) })
	s.term.RegisterCsiHandler(xterm.FunctionIdentifier{Final: 'J'}, s.eraseRows)
	s.shown.current = false
	s.trackBuffer()
	s.limitHistory()
	// A new emulator after a panic has no rows. The row log keeps its rows.
	s.rows.lines, s.rows.next, s.rows.skip = s.term.NormalBuffer().Lines, 0, 0
}

// Size returns the current size of the terminal.
func (s *State) Size() protocol.Size {
	return protocol.Size{Rows: uint16(s.term.Rows()), Cols: uint16(s.term.Cols())}
}

// BracketedPaste reports that the application turned on bracketed paste.
func (s *State) BracketedPaste() bool {
	return s.term.DecPrivateModes().BracketedPasteMode
}

func (s *State) trackBuffer() {
	lines := s.term.NormalBuffer().Lines
	if lines == s.lines {
		return
	}
	s.lines, s.trim, s.epoch = lines, 0, s.epoch+1
	lines.OnTrimEmitter.Event(func(n int) { s.trim += int64(n) })
}

// limitHistory applies the row limit of the current width to the normal buffer.
// xterm-go sets the length of a buffer only when it makes the buffer or resizes it. Its
// own limit is MaxScrollbackRows, so a resize reflows all rows before this trims them.
func (s *State) limitHistory() {
	rows := ScrollbackRows(s.term.Cols())
	lines := s.term.NormalBuffer().Lines
	if length := s.term.Rows() + rows; lines.MaxLength() != length {
		s.trimHistory(rows)
		lines.SetMaxLength(length)
	}
}

// trimHistory drops the oldest normal-buffer rows above this number of history rows. It
// adjusts the buffer as xterm-go Buffer.Resize does when it decreases the buffer length.
func (s *State) trimHistory(rows int) {
	b := s.term.NormalBuffer()
	if n := b.Lines.Length() - s.term.Rows() - rows; n > 0 {
		b.Lines.TrimStart(n)
		b.YBase = max(b.YBase-n, 0)
		b.YDisp = max(b.YDisp-n, 0)
		b.SavedState.Y = max(b.SavedState.Y-n, 0)
	}
}

// resize changes the size of the emulator and applies the row limit of the new width.
func (s *State) resize(cols, rows int) {
	narrower := cols < s.term.Cols()
	if cols > s.term.Cols() {
		// xterm-go widens all history rows before it joins wrapped rows. Drop the oldest
		// rows first, so that the resize allocates no more than widenCells.
		s.trimHistory(widenCells / cols)
	}
	// The moves change no row number of the buffer. Thus beforeReflow sees them, and the
	// log gets the rows that leave the screen before the resize can drop old rows.
	s.pullHistory(rows)
	s.pushHistory(rows)
	resume := s.beforeReflow()
	s.term.Resize(cols, rows)
	resume()
	s.limitHistory()
	if narrower {
		// xterm-go makes the new rows of a reflow at the earlier width. When it makes a
		// row narrower, it keeps the array of the row. Release the extra cells of the
		// rows that stay, so that their memory follows the new width.
		lines := s.term.NormalBuffer().Lines
		for i := range lines.Length() {
			lines.Get(i).CleanupMemory()
		}
	}
	s.epoch++ // A resize can reflow history. Send a fresh view.
}

// A resize can move rows between the screen and the history of the normal buffer.
// pullHistory and pushHistory move them as most native terminals do: the bottom row of
// the screen stays in place, also with rows below the cursor. xterm-go moves rows only
// while no row is below the cursor. Claude Code keeps its status rows below its cursor.
// After a resize, it erases the screen and draws again the rows that it expects there.
// When the rows differ, its text shows twice or a part of it is lost.

// pullHistory moves history rows back to the screen before a resize to more rows.
func (s *State) pullHistory(rows int) {
	b := s.term.NormalBuffer()
	n := min(rows-s.term.Rows(), b.YBase)
	if n <= 0 || b.Lines.Length() != b.YBase+s.term.Rows() {
		return
	}
	b.YBase -= n
	b.YDisp = max(b.YDisp-n, 0)
	b.Y += n
}

// pushHistory moves the top rows of the screen into the history before a resize to fewer
// rows. The rows below the cursor stay. While the history is empty, the screen did not
// scroll, so its empty rows at the end were never used. They go first, and the top rows
// stay, for example the first prompt of a shell.
func (s *State) pushHistory(rows int) {
	b := s.term.NormalBuffer()
	n := s.term.Rows() - rows
	if n <= 0 || b.Lines.Length() != b.YBase+s.term.Rows() {
		return
	}
	if b.YBase == 0 {
		for y := s.term.Rows() - 1; n > 0 && y > b.Y && b.Lines.Get(y).GetTrimmedLength() == 0; y-- {
			b.Lines.Pop()
			n--
		}
	}
	k := min(n, b.Y)
	if k <= 0 {
		return
	}
	if b.YDisp == b.YBase {
		b.YDisp += k
	}
	b.YBase += k
	b.Y -= k
}

// Apply feeds one event to the emulator. Live output and the replay of a stored run both
// use it. An emulator panic must not stop the server and every session with it. Apply
// logs the panic and starts a blank emulator for this terminal. The archive keeps the
// original bytes, so the reset loses only the rendered screen and history.
func (s *State) Apply(event history.Event) (responses []byte, err error) {
	s.shown.current = false
	return s.apply(event)
}

// ApplyChange applies one event like Apply. It also tells whether the event changed what
// a view shows: a character, a color, or a style of a screen cell, or the rows in
// history. A cursor move, a title, an input mode, a bell, and a query are not changes.
// The comparison reads each cell of the screen, so use it only for the events whose
// change matters.
func (s *State) ApplyChange(event history.Event) (responses []byte, changed bool, err error) {
	if !s.shown.current {
		s.copyScreen(&s.shown)
	}
	responses, err = s.apply(event)
	return responses, s.compareScreen(), err
}

// Mark keeps a copy of what a view shows now. SameAsMark then tells whether later events
// changed it, also when they changed it and changed it back.
func (s *State) Mark() { s.copyScreen(&s.mark) }

// SameAsMark tells whether a view shows the same screen and the same rows in history as
// at the latest Mark call. It uses the comparison of ApplyChange. It is false without a
// Mark call.
func (s *State) SameAsMark() bool {
	c, t := &s.mark, s.term
	active := t.Buffer()
	first, end := s.historyRows()
	if !c.current || c.buffer != active || c.epoch != s.epoch || c.first != first || c.end != end || len(c.rows) != t.Rows() {
		return false
	}
	for y, saved := range c.rows {
		line := active.Lines.Get(active.YBase + y)
		if !c.sameCells(line, saved) && renderLine(line, t.Cols()) != renderLine(saved, t.Cols()) {
			return false
		}
	}
	return true
}

// historyRows returns the row numbers of the history of the normal buffer: its first row
// and the row after its last row. Row numbers count from the start of the buffer, as in
// historyCache. New rows move the end. A history limit and an erase of the history move
// the first row.
func (s *State) historyRows() (first, end int64) {
	return s.trim, s.trim + int64(s.term.NormalBuffer().YBase)
}

// copyScreen copies the rows of the screen into c. It reuses the copies of earlier rows.
func (s *State) copyScreen(c *shown) {
	t := s.term
	active := t.Buffer()
	c.current, c.buffer, c.epoch = true, active, s.epoch
	c.first, c.end = s.historyRows()
	if c.a == nil {
		c.a, c.b, c.empty = xterm.NewCellData(), xterm.NewCellData(), &xterm.ExtendedAttrs{}
	}
	c.rows = slices.Grow(c.rows[:0], t.Rows())[:t.Rows()]
	for y := range c.rows {
		c.rows[y] = copyRow(c.rows[y], active.Lines.Get(active.YBase+y))
	}
}

// compareScreen tells whether the screen differs from shown. Then it updates shown.
func (s *State) compareScreen() bool {
	c, t := &s.shown, s.term
	active := t.Buffer()
	first, end := s.historyRows()
	if !c.current || c.buffer != active || c.epoch != s.epoch || c.first != first || c.end != end || len(c.rows) != t.Rows() {
		// A reset, another buffer, a reflow, or other history rows.
		s.copyScreen(c)
		return true
	}
	changed := false
	for y, saved := range c.rows {
		line := active.Lines.Get(active.YBase + y)
		if c.sameCells(line, saved) {
			continue
		}
		// Other cells can give the same row, for example a color in another SGR form, or
		// a protected cell. renderLine draws what a view shows.
		if renderLine(line, t.Cols()) != renderLine(saved, t.Cols()) {
			changed = true
		}
		c.rows[y] = copyRow(saved, line)
	}
	return changed
}

// copyRow returns a copy of line. It reuses the memory of saved when it can.
func copyRow(saved, line *xterm.BufferLine) *xterm.BufferLine {
	switch {
	case line == nil:
		return nil
	case saved == nil:
		return line.Clone()
	}
	saved.CopyFrom(line)
	return saved
}

// sameCells tells whether two rows have the same cells: the same characters, colors,
// styles, and other attributes. It allocates nothing.
func (c *shown) sameCells(line, saved *xterm.BufferLine) bool {
	if line == nil || saved == nil {
		return line == saved
	}
	if line.Len != saved.Len {
		return false
	}
	a, b := c.a, c.b
	for x := range line.Len {
		a.Extended, b.Extended = c.empty, c.empty
		line.LoadCell(x, a)
		saved.LoadCell(x, b)
		if a.Content != b.Content || a.Fg != b.Fg || a.Bg != b.Bg || a.CombinedData != b.CombinedData {
			return false
		}
		// Equal Bg values have the same flag for extended attributes, such as the underline
		// style and color.
		if a.HasExtendedAttrs() != 0 && extended(a) != extended(b) {
			return false
		}
	}
	return true
}

func extended(cell *xterm.CellData) uint32 {
	if cell.Extended == nil {
		return 0
	}
	return cell.Extended.Ext()
}

func (s *State) apply(event history.Event) (responses []byte, err error) {
	s.responses = nil
	target := s.Size()
	defer func() {
		if r := recover(); r != nil {
			log.Printf("session %s: terminal emulator panic at event %d (%s); the view starts again blank: %v\n%s", event.SessionID, event.Seq, event.Kind, r, debug.Stack())
			s.reset(target) // The new buffer starts a new epoch, so views get a full frame.
			responses, err = nil, nil
		}
	}()
	switch event.Kind {
	case history.EventStart, history.EventResize:
		var size protocol.Size
		if err := json.Unmarshal(event.Data, &size); err != nil || !ValidSize(size) {
			return nil, fmt.Errorf("unsupported terminal size at event %d (2–512 columns, 1–256 rows)", event.Seq)
		}
		target = size // After a reset, keep the size that the PTY and the views now use.
		if int(size.Cols) != s.term.Cols() || int(size.Rows) != s.term.Rows() {
			s.resize(int(size.Cols), int(size.Rows))
		}
	case history.EventOutput:
		s.term.Write(event.Data)
	default:
		// The other kinds do not change the screen.
	}
	s.trackBuffer()
	s.collectRows()
	s.limitHistory()
	return s.responses, nil
}

// View contains derived display data. It excludes executable OSC sequences, terminal
// queries, clipboard operations, and native process state.
type View struct {
	Size    protocol.Size `json:"size"`
	History []string      `json:"history"`
	Lines   []string      `json:"lines"`
	Offset  int64         `json:"offset"`
	Epoch   int64         `json:"epoch"`
	CursorX int           `json:"cursorX"`
	CursorY int           `json:"cursorY"`
	Modes   string        `json:"modes"`
	// Reports describes the reports of a live view that shows this frame. A saved view
	// does not need it.
	Reports Reports `json:"-"`
	// histGen identifies the historyCache reset that produced History. Two views with the
	// same non-zero histGen hold identical rendered strings at every overlapping offset.
	histGen uint64
}

// sharedHistory returns a capped sub-slice of rows. Setting the capacity to the length
// prevents appends to a View from overwriting historyCache.rows. Appends to
// historyCache.rows still reuse spare capacity beyond the length of earlier views.
func sharedHistory(rows []string) []string {
	if len(rows) == 0 {
		return nil
	}
	return rows[:len(rows):len(rows)]
}

// ScreenTail returns the last nonempty rows of the active screen without scrollback.
func (s *State) ScreenTail(limit int) []string {
	t := s.term
	b := t.Buffer()
	var rows []string
	for y := t.Rows() - 1; y >= 0 && len(rows) < limit; y-- {
		line := strings.TrimSpace(b.TranslateBufferLineToString(b.YBase+y, true, 0, t.Cols()))
		if line != "" {
			rows = append(rows, line)
		}
	}
	slices.Reverse(rows)
	return rows
}

func (s *State) View() *View {
	v := s.screen(false)
	v.History = sharedHistory(s.history.rows)
	v.histGen = s.history.gen
	return v
}

// KeyboardView shows the current screen on a host terminal. Never enable
// mouse or focus reports there. They would arrive as ordinary keystrokes.
func (s *State) KeyboardView() *View {
	v := s.screen(true)
	v.Offset = 0
	v.Reports = Reports{}
	return v
}

// screen updates the history cache and returns a view without history rows.
func (s *State) screen(keyboard bool) *View {
	t := s.term
	s.syncHistory()
	v := &View{Size: protocol.Size{Cols: uint16(t.Cols()), Rows: uint16(t.Rows())}, Offset: s.history.first, Epoch: s.epoch,
		CursorX: min(t.CursorX(), t.Cols()-1), CursorY: t.CursorY(), Modes: inputModes(t, keyboard),
		Reports: reports(t.DecPrivateModes(), t.Rows(), t.Cols())}
	active := t.Buffer()
	for y := 0; y < t.Rows(); y++ {
		v.Lines = append(v.Lines, renderLine(active.Lines.Get(active.YBase+y), t.Cols()))
	}
	return v
}

// row renders a normal-buffer row. The row number counts from the start of the buffer.
func (s *State) row(y int64, cols int) string {
	return renderLine(s.term.NormalBuffer().Lines.Get(int(y-s.trim)), cols)
}

// syncHistory keeps the newest history rows that fit in historyBudget. It renders only
// new rows. The first kept row moves only forward until a reset or reflow.
func (s *State) syncHistory() {
	c, cols := &s.history, s.term.Cols()
	end := s.trim + int64(s.term.NormalBuffer().YBase)
	if c.cols != cols || c.epoch != s.epoch || c.end() > end {
		c.reset(cols, s.epoch, s.trim)
	}
	c.dropTo(s.trim)
	// Render from the newest row back. Stop when the new rows alone fill the budget.
	var added []string
	bytes := 0
	for y := end - 1; y >= c.end(); y-- {
		row := s.row(y, cols)
		if bytes+rowCost(row) > historyBudget {
			break
		}
		added = append(added, row)
		bytes += rowCost(row)
	}
	if c.end()+int64(len(added)) < end {
		c.reset(cols, s.epoch, end-int64(len(added)))
	}
	slices.Reverse(added)
	for _, row := range added {
		c.add(row)
	}
	drop := 0
	for bytes := c.bytes; bytes > historyBudget && drop < len(c.rows); drop++ {
		bytes -= rowCost(c.rows[drop])
	}
	if drop > 0 {
		c.dropTo(c.first + int64(drop))
	}
}

// TrimHistory keeps only the newest history rows within the row limit of the view width.
func (v *View) TrimHistory() {
	if excess := len(v.History) - ScrollbackRows(int(v.Size.Cols)); excess > 0 {
		v.Offset += int64(excess)
		v.History = v.History[excess:]
	}
}

func renderLine(line *xterm.BufferLine, cols int) string {
	if line == nil {
		return "\x1b[0m\x1b[K"
	}
	length := min(cols, line.GetNoBgTrimmedLength())
	if length == 0 {
		if cols > 0 {
			return "\x1b[0m\x1b[K"
		}
		return "\x1b[0m"
	}
	var out strings.Builder
	out.Grow(length + 32)
	var styleBuf [64]byte
	var lastStyleBuf [64]byte
	var lastStyle []byte
	var emptyExt xterm.ExtendedAttrs
	var cellA, cellB xterm.CellData
	cellA.Extended = &emptyExt
	cellB.Extended = &emptyExt
	cell, previous := &cellA, &cellB
	for x := 0; x < length; x++ {
		cell.Extended = &emptyExt
		line.LoadCell(x, cell)
		w := cell.GetWidth()
		if w == 0 {
			continue
		}
		if x+w > cols {
			length = x
			break
		}
		// Other attributes can give the same style, for example a color in another SGR
		// form. Write a style only when it changes, so that equal cells give equal rows.
		if len(lastStyle) == 0 || cell.Fg != previous.Fg || cell.Bg != previous.Bg || (cell.Bg&xterm.BgFlagHasExtended != 0 && !cell.AttributesEqual(previous)) {
			style := appendCellStyle(styleBuf[:0], cell)
			if !bytes.Equal(style, lastStyle) {
				lastStyle = append(lastStyleBuf[:0], style...)
				out.Write(style)
			}
		}
		// Untrusted text must not add a control sequence to a rendered row.
		if cell.IsCombined() == 0 {
			cp := cell.Content & xterm.ContentCodepointMask
			if cp == 0 {
				out.WriteByte(' ')
			} else if cp >= 0x20 && cp <= 0x7e {
				out.WriteByte(byte(cp))
			} else if r := rune(cp); !unicode.IsControl(r) {
				out.WriteRune(r)
			}
		} else {
			chars := cell.CombinedData
			if chars == "" {
				out.WriteByte(' ')
			} else {
				for _, r := range chars {
					if !unicode.IsControl(r) {
						out.WriteRune(r)
					}
				}
			}
		}
		cell, previous = previous, cell
	}
	out.WriteString("\x1b[0m")
	if length < cols {
		out.WriteString("\x1b[K")
	}
	return out.String()
}

func appendCellStyle(buf []byte, c *xterm.CellData) []byte {
	buf = append(buf, "\x1b[0"...)
	if c.IsBold() != 0 {
		buf = append(buf, ";1"...)
	}
	if c.IsDim() != 0 {
		buf = append(buf, ";2"...)
	}
	if c.IsItalic() != 0 {
		buf = append(buf, ";3"...)
	}
	if c.IsBlink() != 0 {
		buf = append(buf, ";5"...)
	}
	if c.IsInverse() != 0 {
		buf = append(buf, ";7"...)
	}
	if c.IsInvisible() != 0 {
		buf = append(buf, ";8"...)
	}
	if c.IsStrikethrough() != 0 {
		buf = append(buf, ";9"...)
	}
	if c.IsOverline() != 0 {
		buf = append(buf, ";53"...)
	}
	if c.IsUnderline() != 0 {
		buf = append(buf, ";4:"...)
		buf = strconv.AppendInt(buf, int64(c.GetUnderlineStyle()), 10)
	}
	buf = appendStyleColor(buf, ";38", c.GetFgColor(), c.IsFgRGB(), c.IsFgPalette())
	buf = appendStyleColor(buf, ";48", c.GetBgColor(), c.IsBgRGB(), c.IsBgPalette())
	if c.IsUnderline() != 0 {
		buf = appendStyleColor(buf, ";58", c.GetUnderlineColor(), c.IsUnderlineColorRGB(), c.IsUnderlineColorPalette())
	}
	return append(buf, 'm')
}

func appendStyleColor(buf []byte, prefix string, value int, rgb, palette bool) []byte {
	if rgb {
		buf = append(buf, prefix...)
		buf = append(buf, ";2;"...)
		buf = strconv.AppendInt(buf, int64((value>>16)&255), 10)
		buf = append(buf, ';')
		buf = strconv.AppendInt(buf, int64((value>>8)&255), 10)
		buf = append(buf, ';')
		return strconv.AppendInt(buf, int64(value&255), 10)
	}
	if palette {
		buf = append(buf, prefix...)
		buf = append(buf, ";5;"...)
		return strconv.AppendInt(buf, int64(value), 10)
	}
	return buf
}

// inputModes returns the sequences that give a view the input modes of the application.
// The modes that are off come first. xterm.js turns mouse tracking off for the reset of
// each tracking mode, and it selects the default encoding for the reset of each mouse
// encoding. A reset after the mode that is on would thus turn that mode off.
func inputModes(t *xterm.Terminal, keyboard bool) string {
	m := t.DecPrivateModes()
	var off, on strings.Builder
	for _, mode := range []struct {
		code int
		on   bool
	}{
		{1, m.ApplicationCursorKeys}, {66, m.ApplicationKeypad}, {2004, m.BracketedPasteMode}, {1004, m.SendFocus},
		{9, m.MouseTrackingMode == "X10"}, {1000, m.MouseTrackingMode == "VT200"},
		{1002, m.MouseTrackingMode == "DRAG"}, {1003, m.MouseTrackingMode == "ANY"},
		{1006, m.MouseEncoding == "SGR"}, {1016, m.MouseEncoding == "SGR_PIXELS"}, {25, !t.IsCursorHidden()},
	} {
		if keyboard && mode.code != 1 && mode.code != 66 && mode.code != 2004 && mode.code != 25 {
			continue
		}
		if mode.on {
			fmt.Fprintf(&on, "\x1b[?%dh", mode.code)
		} else {
			fmt.Fprintf(&off, "\x1b[?%dl", mode.code)
		}
	}
	return off.String() + on.String()
}

// PlainText returns the history rows and screen lines without styles or escape
// sequences, one row on each line. It is derived text for readers such as a new agent.
// It removes trailing spaces and empty rows at the start and end.
func (v *View) PlainText() string {
	var rows []string
	for _, row := range slices.Concat(v.History, v.Lines) {
		var parser history.Text
		rows = append(rows, strings.TrimRight(parser.Push([]byte(row)), " "))
	}
	for len(rows) > 0 && rows[0] == "" {
		rows = rows[1:]
	}
	for len(rows) > 0 && rows[len(rows)-1] == "" {
		rows = rows[:len(rows)-1]
	}
	if len(rows) == 0 {
		return ""
	}
	return strings.Join(rows, "\n") + "\n"
}

// Render compares the current view with the last acknowledged view. It generates
// history scrolling from rendered rows. It does not copy PTY bytes. A reset or reflow
// replaces the baseline.
func (v *View) Render(previous *View) (data []byte, full bool) {
	full = previous == nil || previous.Size != v.Size || previous.Epoch != v.Epoch
	var added []string
	if !full {
		oldEnd := previous.Offset + int64(len(previous.History))
		end := v.Offset + int64(len(v.History))
		if v.Offset < previous.Offset || v.Offset > oldEnd || end < oldEnd || (end == oldEnd && v.Offset != previous.Offset) {
			full = true
		} else {
			overlap := int(oldEnd - v.Offset)
			samePrefix := v.histGen != 0 && v.histGen == previous.histGen
			if !samePrefix {
				samePrefix = slices.Equal(previous.History[int(v.Offset-previous.Offset):], v.History[:overlap])
			}
			if !samePrefix {
				full = true
			} else {
				added = v.History[overlap:]
			}
		}
	}
	var out strings.Builder
	// The client only displays frames. It uses no source scroll regions, origin mode, or
	// autowrap. Explicit cell positions work for normal and alternate screens.
	const prefix = "\x1b[?7l\x1b[?6l\x1b[4l\x1b[r\x1b[0m"
	out.WriteString(prefix)
	if !full {
		for _, line := range added {
			out.WriteString("\x1b[H")
			out.WriteString(line)
			fmt.Fprintf(&out, "\x1b[%d;1H\r\n", v.Size.Rows)
		}
		for y, line := range v.Lines {
			if len(added) > 0 || line != previous.Lines[y] {
				fmt.Fprintf(&out, "\x1b[%d;1H", y+1)
				out.WriteString(line)
			}
		}
		// A frame must fit in one protocol message. Send a full frame that fits instead.
		if out.Len() > frameLimit {
			full = true
			out.Reset()
			out.WriteString(prefix)
		}
	}
	if full {
		out.WriteString("\x1b[2J\x1b[3J\x1b[H")
		for _, line := range v.History[v.fullFrameStart():] {
			out.WriteString(line)
			out.WriteString("\r\n")
		}
		// Populate all screen rows to place every history row above the viewport.
		for i, line := range v.Lines {
			if i > 0 {
				out.WriteString("\r\n")
			}
			out.WriteString(line)
		}
	}
	// The view reset its modes for a full frame. After another frame, it has the modes
	// of the previous frame.
	if full {
		out.WriteString(v.Modes)
	} else {
		out.WriteString(modeChanges(previous.Modes, v.Modes))
	}
	fmt.Fprintf(&out, "\x1b[%d;%dH", v.CursorY+1, v.CursorX+1)
	return []byte(out.String()), full
}

// modeChanges returns the sequences of next for the modes that differ from previous. A
// frame must not write a mode that did not change. xterm.js stops the reports of a mouse
// gesture when it parses the reset of a mouse tracking mode, also when the next sequence
// sets the mode again. The modes that turn off come first, because that reset turns all
// mouse tracking off.
func modeChanges(previous, next string) string {
	before, _ := modeValues(previous)
	after, codes := modeValues(next)
	var off, on strings.Builder
	for _, code := range codes {
		if value, known := before[code]; known && value == after[code] {
			continue
		}
		if after[code] {
			fmt.Fprintf(&on, "\x1b[?%dh", code)
		} else {
			fmt.Fprintf(&off, "\x1b[?%dl", code)
		}
	}
	return off.String() + on.String()
}

// modeValues reads the private mode sequences of a view. It returns the last value of
// each mode and the mode codes in their first order.
func modeValues(modes string) (values map[int]bool, codes []int) {
	values = map[int]bool{}
	for _, sequence := range strings.Split(modes, "\x1b[?") {
		if len(sequence) < 2 {
			continue
		}
		code, err := strconv.Atoi(sequence[:len(sequence)-1])
		if err != nil {
			continue
		}
		if _, known := values[code]; !known {
			codes = append(codes, code)
		}
		values[code] = sequence[len(sequence)-1] == 'h'
	}
	return values, codes
}

// fullFrameStart returns the first history row that a full frame sends. A full frame
// always contains the screen. It omits the oldest history rows that exceed frameLimit.
func (v *View) fullFrameStart() int {
	room := frameLimit - len(v.Modes) - 64
	for _, line := range v.Lines {
		room -= rowCost(line)
	}
	first := len(v.History)
	for first > 0 && room >= rowCost(v.History[first-1]) {
		first--
		room -= rowCost(v.History[first])
	}
	return first
}

package ui

// scrollList is the vertical list every scrolling part of the window uses:
// a layout.List with a scrollbar of its own. material.List's bar did not
// follow the mouse (#200): it takes the grab point from the first move
// instead of the press, applies a move only after the frame is drawn, adds
// up rounded steps, and measures in averages of whatever rows are in view,
// so between rows of unequal height the thumb leapt and even ran backwards.
//
// Here the thumb is an absolute position, as in a native scrollbar: where
// the pointer is, less where on the thumb it took hold, is how far along
// the content is.

import (
	"image"
	"math"

	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
)

const (
	// scrollBarW is the strip the bar takes from the content.
	scrollBarW unit.Dp = 10
	// scrollGrabW is the strip that takes the mouse. It reaches over the
	// blank margin beside the content, which is at least 6dp in every list.
	scrollGrabW unit.Dp = 16
	// scrollThumbW and scrollThumbHotW are the thumb's width at rest, and
	// under the pointer or held.
	scrollThumbW    unit.Dp = 6
	scrollThumbHotW unit.Dp = 8
	// scrollThumbMin is the shortest thumb: a long log still leaves
	// something to take hold of.
	scrollThumbMin unit.Dp = 38
	scrollBarPad   unit.Dp = 2 // above and below the thumb's travel
	// scrollExactRows is the longest list whose rows are all measured, so
	// its places can be counted in pixels (scrollRows).
	scrollExactRows = 100
)

// scrollList holds the list's state between frames. Window goroutine only.
type scrollList struct {
	layout.List
	bar scrollBar
	// heights are the rows' heights, as laid out or measured this frame.
	heights map[int]int
}

// scrollBar is the thumb as last drawn (px from the bar's top), which is
// what the pointer's events are about, and the drag holding it.
type scrollBar struct {
	top, length int
	pad, travel int // where the travel starts, and how far the thumb can go

	hovered, dragging bool
	pid               pointer.ID
	grab              float32 // where the thumb is held, from its top
}

// Layout draws rows 0 to n-1 and, when they do not fit, the scrollbar on
// their right. A row keeps at least 6dp of its right side blank
// (scrollGrabW).
func (s *scrollList) Layout(gtx C, n int, row layout.ListElement) D {
	s.Axis = layout.Vertical
	size := gtx.Constraints.Max
	rowGtx := gtx
	rowGtx.Constraints.Max.X = max(size.X-gtx.Dp(scrollBarW), 0)
	rowGtx.Constraints.Min.X = min(gtx.Constraints.Min.X, rowGtx.Constraints.Max.X)
	rowGtx.Constraints.Min.Y, rowGtx.Constraints.Max.Y = 0, 1e6 // as layout.List gives its rows
	if s.heights == nil {
		s.heights = map[int]int{}
	}
	if n > 1 {
		// A lone row is a whole page: its height last frame will do for a
		// drag, rather than laying it out twice.
		clear(s.heights)
	}
	// height measures a row that was not laid out this frame, without
	// drawing it or letting it take events.
	height := func(i int) int {
		h, ok := s.heights[i]
		if !ok {
			m := op.Record(gtx.Ops)
			h = row(rowGtx.Disabled(), i).Size.Y
			m.Stop()
			s.heights[i] = h
		}
		return h
	}

	rows := scrollRows{n: n, viewH: size.Y, height: height}

	// Move first, then draw, so the thumb is under the pointer in this very
	// frame.
	if at, moved := s.bar.update(gtx); moved && n > 0 {
		s.Position = rows.position(at)
	}
	// The list spans the bar too: the mouse wheel works over it.
	gtx.Constraints.Min.X = size.X
	d := s.List.Layout(gtx, n, func(gtx C, i int) D {
		gtx.Constraints = rowGtx.Constraints
		d := row(gtx, i)
		s.heights[i] = d.Size.Y
		return d
	})

	last := rows.last()
	if last <= 0 {
		s.bar.dragging = false // it all fits: there is nothing to hold
		return d
	}
	s.bar.draw(gtx, rows.place(s.Position)/last, 1-last/rows.above(n))
	return d
}

// scrollRows counts the places in a list of n rows, never in an estimated
// length, which would change with the rows that happen to be in view. A
// short list is counted in pixels. A long one is counted in rows and the
// part of a row: that costs one viewport of rows however long it is and is
// just as exact at both ends, and with that many rows the uneven ones even
// out.
type scrollRows struct {
	n, viewH int
	height   func(int) int
}

// size is what row i counts for.
func (r scrollRows) size(i int) float64 {
	if r.n > scrollExactRows {
		return 1
	}
	return float64(r.height(i))
}

// above is the place where row i starts; above(n) is the whole list.
func (r scrollRows) above(i int) float64 {
	if r.n > scrollExactRows {
		return float64(i)
	}
	sum := 0.0
	for j := range i {
		sum += r.size(j)
	}
	return sum
}

// place is where p has the top of the viewport.
func (r scrollRows) place(p layout.Position) float64 {
	at := r.above(p.First)
	if p.First < r.n {
		if h := r.height(p.First); h > 0 {
			at += r.size(p.First) * float64(p.Offset) / float64(h)
		}
	}
	return at
}

// last is the place at the top of the viewport when the list is scrolled to
// its end; 0 when everything fits.
func (r scrollRows) last() float64 {
	sum := 0
	for i := r.n - 1; i >= 0; i-- {
		h := r.height(i)
		if sum += h; sum > r.viewH {
			return r.above(i) + r.size(i)*float64(sum-r.viewH)/float64(h)
		}
	}
	return 0
}

// position is the list position at (0 to 1) of the way to the end.
func (r scrollRows) position(at float64) layout.Position {
	if at >= 1 {
		return layout.Position{First: r.n, BeforeEnd: true} // laid out back from the end
	}
	rest := at * r.last()
	i := 0
	if r.n > scrollExactRows {
		i = int(rest)
		rest -= float64(i)
	} else {
		for i < r.n-1 && rest >= r.size(i) {
			rest -= r.size(i)
			i++
		}
	}
	off := 0
	if size := r.size(i); size > 0 {
		off = int(math.Round(rest / size * float64(r.height(i))))
	}
	return layout.Position{First: i, Offset: off, BeforeEnd: true}
}

// update takes the pointer's events. moved is whether they moved the thumb,
// and at how far down its travel (0 to 1) it is then.
func (b *scrollBar) update(gtx C) (at float64, moved bool) {
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: b, Kinds: pointer.Press | pointer.Drag | pointer.Release |
			pointer.Cancel | pointer.Enter | pointer.Leave})
		if !ok {
			return at, moved
		}
		e, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		switch e.Kind {
		case pointer.Enter:
			b.hovered = true
		case pointer.Leave:
			b.hovered = false
		case pointer.Cancel:
			// A cancel carries no pointer ID: it ends whatever drag there is.
			b.hovered, b.dragging = false, false
		case pointer.Release:
			if e.PointerID == b.pid {
				b.dragging = false
			}
		case pointer.Press:
			if e.Source == pointer.Mouse && e.Buttons != pointer.ButtonPrimary {
				break
			}
			b.dragging, b.pid = true, e.PointerID
			// Nothing else gets this press: a touch would also drag the
			// list, or the page around it.
			gtx.Execute(pointer.GrabCmd{Tag: b, ID: e.PointerID})
			b.grab = e.Position.Y - float32(b.top)
			if b.grab < 0 || b.grab >= float32(b.length) {
				// The empty track: the thumb comes to the pointer, centred
				// on it as far as its travel allows, and is held there.
				b.grab = float32(b.length) / 2
				at, moved = b.at(e.Position.Y), true
				b.grab = e.Position.Y - float32(b.pad) - float32(at)*float32(b.travel)
			}
		case pointer.Drag:
			if b.dragging && e.PointerID == b.pid {
				at, moved = b.at(e.Position.Y), true
			}
		}
	}
}

// at is how far down its travel the thumb is with the pointer at y.
func (b *scrollBar) at(y float32) float64 {
	if b.travel <= 0 {
		return 0
	}
	return min(max(float64(y-b.grab-float32(b.pad))/float64(b.travel), 0), 1)
}

// draw draws the thumb at (0 to 1) of the way down, as long as shown (the
// part of the content in view), over the right edge of gtx's space.
func (b *scrollBar) draw(gtx C, at, shown float64) {
	size := gtx.Constraints.Max
	b.pad = gtx.Dp(scrollBarPad)
	track := max(size.Y-2*b.pad, 0)
	b.length = min(max(int(math.Round(shown*float64(track))), gtx.Dp(scrollThumbMin)), track)
	b.travel = track - b.length
	b.top = b.pad + int(math.Round(min(max(at, 0), 1)*float64(b.travel)))

	thumbW, col := gtx.Dp(scrollThumbW), colText
	col.A = 150
	if b.hovered || b.dragging {
		thumbW, col.A = gtx.Dp(scrollThumbHotW), 200
	}
	x := size.X - (gtx.Dp(scrollBarW)+thumbW)/2
	thumb := image.Rect(x, b.top, x+thumbW, b.top+b.length)
	paint.FillShape(gtx.Ops, col, clip.UniformRRect(thumb, thumbW/2).Op(gtx.Ops))

	// The wheel passes through to the list underneath.
	defer pointer.PassOp{}.Push(gtx.Ops).Pop()
	defer clip.Rect(image.Rect(size.X-gtx.Dp(scrollGrabW), 0, size.X, size.Y)).Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, b)
}

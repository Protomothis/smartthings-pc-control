package ui

import (
	"fmt"
	"image"
	"math"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/Protomothis/smartthings-pc-control/gui"
)

// scrollRig drives a scrollList that fills its window with pointer events.
type scrollRig struct {
	list   *scrollList
	layout func(C) D
	source pointer.Source
	scale  float32
	size   image.Point

	router input.Router
	ops    op.Ops
	at     time.Duration
	down   bool
}

func (r *scrollRig) frame() {
	r.ops.Reset()
	r.layout(layout.Context{
		Ops:         &r.ops,
		Metric:      unit.Metric{PxPerDp: r.scale, PxPerSp: r.scale},
		Constraints: layout.Exact(r.size),
		Now:         time.Now(),
		Source:      r.router.Source(),
	})
	r.router.Frame(&r.ops)
}

// send queues one event at window pixel (x, y) and draws the frame it asks
// for.
func (r *scrollRig) send(kind pointer.Kind, x, y float32) {
	r.at += 8 * time.Millisecond
	switch kind {
	case pointer.Press:
		r.down = true
	case pointer.Release:
		r.down = false
	}
	e := pointer.Event{Kind: kind, Source: r.source, PointerID: 1, Position: f32.Pt(x, y), Time: r.at}
	if r.down {
		e.Buttons = pointer.ButtonPrimary
	}
	r.router.Queue(e)
	r.frame()
}

// barX is the middle of the strip the bar takes.
func (r *scrollRig) barX() float32 { return float32(r.size.X) - 5*r.scale }

func (r *scrollRig) end() float32 { return float32(r.list.bar.pad + r.list.bar.travel) }

// blankRows is a list of blank rows of the given heights (dp).
func blankRows(heights ...unit.Dp) func(*scrollList) func(C) D {
	return func(s *scrollList) func(C) D {
		return func(gtx C) D {
			return s.Layout(gtx, len(heights), func(gtx C, i int) D {
				return D{Size: image.Pt(gtx.Constraints.Max.X, gtx.Dp(heights[i]))}
			})
		}
	}
}

// The thumb is held where it was taken and stays under the pointer to both
// ends, whatever the rows' heights and the scaling (#200).
func TestScrollbarFollowsPointer(t *testing.T) {
	log := make([]unit.Dp, 300)
	for i := range log {
		log[i] = 22
		if i%17 == 0 {
			log[i] = 140 // a wrapped line
		}
	}
	lists := []struct {
		name string
		make func() (*scrollList, func(C) D)
	}{
		{"home", func() (*scrollList, func(C) D) {
			u := sampleUI(gui.LangKo, false)
			return &u.homeList, u.layout
		}},
	}
	for _, l := range []struct {
		name    string
		heights []unit.Dp
	}{
		{"one tall row", []unit.Dp{2600}},
		{"cards", []unit.Dp{70, 420, 150, 390, 260, 230, 520, 60}},
		{"barely too tall", []unit.Dp{120, 300, 90, 200, 160}},
		{"log", log},
	} {
		lists = append(lists, struct {
			name string
			make func() (*scrollList, func(C) D)
		}{l.name, func() (*scrollList, func(C) D) {
			s := new(scrollList)
			return s, blankRows(l.heights...)(s)
		}})
	}
	for _, l := range lists {
		for _, scale := range []float32{1, 1.75} {
			for _, src := range []pointer.Source{pointer.Mouse, pointer.Touch} {
				t.Run(fmt.Sprintf("%s/%v/%v", l.name, scale, src), func(t *testing.T) {
					s, w := l.make()
					r := &scrollRig{list: s, layout: w, source: src, scale: scale,
						size: image.Pt(int(winW*scale), int(winH*scale))}
					r.frame()
					r.frame()
					testScrollDrag(t, r)
				})
			}
		}
	}
}

func testScrollDrag(t *testing.T, r *scrollRig) {
	s, b := r.list, &r.list.bar
	start := float32(b.pad)
	// near checks the thumb is where it should be, but for the rounding to
	// whole pixels.
	near := func(what string, want float32) {
		t.Helper()
		if got := float32(b.top); math.Abs(float64(got-want)) > 1.5 {
			t.Fatalf("%s: thumb at %v, want %v", what, got, want)
		}
	}
	x := r.barX()
	for _, held := range []float32{0, 0.5, 1} {
		grab := held * float32(b.length-1)
		r.send(pointer.Press, x, start+grab)
		near("press on the thumb", start)
		// Down in steps past the end, straying off the bar; then back up.
		last := s.Position
		for top := start; top < r.end()+40; top += 5 {
			r.send(pointer.Move, x-top/2, top+grab)
			near("drag down", min(top, r.end()))
			if p := s.Position; p.First < last.First || p.First == last.First && p.Offset < last.Offset {
				t.Fatalf("drag down: the content went back from %+v to %+v", last, p)
			}
			last = s.Position
		}
		if s.Position.BeforeEnd {
			t.Fatalf("the end is out of reach: %+v", s.Position)
		}
		for top := r.end(); top > start-40; top -= 20 {
			r.send(pointer.Move, x+40, top+grab)
			near("drag up", max(top, start))
		}
		if s.Position.First != 0 || s.Position.Offset != 0 {
			t.Fatalf("the start is out of reach: %+v", s.Position)
		}
		r.send(pointer.Release, x, start+grab)
	}

	// The empty track: the thumb comes to the pointer and is held there.
	y := max(r.end()-10+float32(b.length)/2, float32(b.top+b.length)+2)
	want := min(y-float32(b.length)/2, r.end())
	r.send(pointer.Press, x, y)
	near("press on the track", want)
	r.send(pointer.Move, x, y-30)
	near("drag from the track", want-30)
	// Losing the window ends the drag, though a cancel names no pointer.
	r.router.Queue(pointer.Event{Kind: pointer.Cancel})
	r.frame()
	r.down = false
	r.send(pointer.Press, x, float32(b.top)+3)
	near("press after a cancel", want-30)
	r.send(pointer.Release, x, float32(b.top)+3)
}

// A short list's thumb shows how much of it is in view, however uneven the
// rows: counted in rows, a few wrapped lines on top of a short log made a
// thumb that covered nearly the whole bar.
func TestScrollbarProportion(t *testing.T) {
	heights := []unit.Dp{200, 200, 200}
	for range 14 {
		heights = append(heights, 20)
	}
	s := new(scrollList)
	r := &scrollRig{list: s, layout: blankRows(heights...)(s), scale: 1, size: image.Pt(480, 440)}
	r.frame()
	r.frame()
	// 440 of 880 are in view.
	if b := s.bar; math.Abs(float64(b.length)/float64(b.length+b.travel)-0.5) > 0.01 {
		t.Errorf("thumb %d of %d, want half", b.length, b.length+b.travel)
	}
}

// The wheel scrolls with the pointer on the bar too, and moves the thumb.
func TestScrollbarWheel(t *testing.T) {
	s := new(scrollList)
	r := &scrollRig{list: s, layout: blankRows(2600)(s), scale: 1.75, size: image.Pt(840, 1260)}
	r.frame()
	r.frame()
	top := s.bar.top
	r.router.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(r.barX(), 300), Scroll: f32.Pt(0, 200)})
	r.frame()
	if s.Position.Offset != 200 || s.bar.top <= top {
		t.Fatalf("offset %d, thumb from %d to %d", s.Position.Offset, top, s.bar.top)
	}
}

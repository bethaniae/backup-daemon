package components

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/bethaniae/backup-daemon/resources"
)

func testMascot(t *testing.T) *Mascot {
	t.Helper()
	sheet, err := ui.DecodeBitmap(resources.DuckySheet)
	if err != nil {
		t.Fatal(err)
	}
	return NewMascot(sheet)
}

func mascotBenchView(m *Mascot) func() {
	return func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16), s.Gap(8)).Children(func() {
			ui.Text("Backup Manager").Style(s.FontSize(18), s.FontWeight(s.Bold))
			for i := 0; i < 16; i++ {
				ui.Row().Style(s.Height(s.Fill), s.Width(s.Fill)).Draw(func(p *ui.Painter, r ui.Rect) {
					p.Fill(r, s.RGB(30, 40, 50), 0)
				})
			}
			ui.Text("Recent runs: success, failure, duration, bytes added")
			ui.Spacer()
			m.MascotView()
		})
	}
}

// testRefresh is the Tester's time between frames.
const testRefresh = 16 * time.Millisecond

// TestMascotIdleDoesNotAskForFrames checks that an idle duck asks for the
// frame its animation changes at, not for one every display refresh.
func TestMascotIdleDoesNotAskForFrames(t *testing.T) {
	m := testMascot(t)
	m.SetActive(true)
	tt := ui.NewTester(mascotBenchView(m), 900, 600)

	// Keep it idle well past the benchmark's horizon.
	m.walking = false
	m.frame = 0
	m.frameAge = 0
	m.idleLeft = time.Hour

	tt.Frame()
	if tt.FrameRequested() {
		t.Fatal("an idle duck asks for another frame before its animation changes")
	}
	if d, ok := tt.NextTimer(); !ok || d > frameIdle+testRefresh {
		t.Fatalf("the idle duck repaints in %v (%v), want about %v", d, ok, frameIdle)
	}

	// The idle loop changes frame every frameIdle.
	frame := m.frame
	tt.Advance(frameIdle + testRefresh)
	if m.frame == frame {
		t.Fatal("the duck did not change frame when its idle frame was due")
	}
}

// TestMascotWalkingAsksForFrames checks that a walking duck keeps asking
// for frames, as its position moves continuously.
func TestMascotWalkingAsksForFrames(t *testing.T) {
	m := testMascot(t)
	m.SetActive(true)
	tt := ui.NewTester(mascotBenchView(m), 900, 600)

	m.walking = true
	m.row = rowWalk
	m.frame = 0
	m.frameAge = 0
	m.direction = 1
	m.x = 0
	m.target = 10000

	// Let the pending idle repaint see the duck walking, which starts its
	// animation rate.
	tt.Advance(frameIdle + testRefresh)
	if d, ok := tt.NextTimer(); !ok || d > time.Second/walkFPS+2*testRefresh {
		t.Fatalf("a walking duck repaints in %v (%v), want about %v", d, ok, time.Second/walkFPS)
	}
	frames := tt.Stats().Frames
	tt.Advance(time.Second)
	if got := tt.Stats().Frames - frames; got < walkFPS/2 {
		t.Fatalf("a walking duck painted %d frames in 1s, want at least %d", got, walkFPS/2)
	}
}

// TestMascotInactiveDoesNotAskForFrames checks that the duck stops asking
// for frames when the window loses focus.
func TestMascotInactiveDoesNotAskForFrames(t *testing.T) {
	m := testMascot(t)
	m.SetActive(false)
	tt := ui.NewTester(mascotBenchView(m), 900, 600)

	m.walking = true
	m.row = rowWalk
	m.target = 10000

	// The repaint an idle duck asked for may still come; after it, the
	// inactive duck asks for none.
	tt.Advance(frameIdle + testRefresh)
	if tt.FrameRequested() {
		t.Fatal("an inactive duck asked for another frame")
	}
	if d, ok := tt.NextTimer(); ok {
		t.Fatalf("an inactive duck left a repaint in %v", d)
	}
}

// TestMascotIdleFrameCount checks that a long idle period paints at its
// two-frame animation's rate, not at 20 fps.
func TestMascotIdleFrameCount(t *testing.T) {
	m := testMascot(t)
	m.SetActive(true)
	tt := ui.NewTester(mascotBenchView(m), 900, 600)

	m.walking = false
	m.frame = 0
	m.frameAge = 0
	m.idleLeft = time.Hour
	tt.Frame()

	frames := tt.Stats().Frames
	tt.Advance(3 * time.Second)
	paints := tt.Stats().Frames - frames
	if want := int(3 * time.Second / frameIdle); paints < want-4 || paints > want+4 {
		t.Fatalf("idle painted %d frames in 3s, want about %d", paints, want)
	}
}

// TestMascotWalkingFrameCount checks that walking keeps painting, unlike
// an idle duck.
func TestMascotWalkingFrameCount(t *testing.T) {
	m := testMascot(t)
	m.SetActive(true)
	tt := ui.NewTester(mascotBenchView(m), 900, 600)

	m.walking = true
	m.row = rowWalk
	m.frame = 0
	m.frameAge = 0
	m.direction = 1
	m.x = 0
	m.target = 10000
	tt.Advance(frameIdle + testRefresh)

	frames := tt.Stats().Frames
	tt.Advance(time.Second)
	if paints := tt.Stats().Frames - frames; paints < walkFPS/2 {
		t.Fatalf("walking painted %d frames in 1s, want at least %d", paints, walkFPS/2)
	}
}

func benchmarkMascot(b *testing.B, setup func(*Mascot)) {
	b.Helper()
	sheet, err := ui.DecodeBitmap(resources.DuckySheet)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		m := NewMascot(sheet)
		m.SetActive(true)
		tt := ui.NewTester(mascotBenchView(m), 900, 600)
		setup(m)
		tt.Frame()
		b.StartTimer()
		tt.Advance(10 * time.Second)
	}
}

func BenchmarkMascotIdle(b *testing.B) {
	benchmarkMascot(b, func(m *Mascot) {
		m.walking = false
		m.frame = 0
		m.frameAge = 0
		m.idleLeft = time.Hour
	})
}

func BenchmarkMascotWalking(b *testing.B) {
	benchmarkMascot(b, func(m *Mascot) {
		m.walking = true
		m.row = rowWalk
		m.frame = 0
		m.frameAge = 0
		m.direction = 1
		m.x = 0
		m.target = 10000
	})
}

func BenchmarkMascotInactive(b *testing.B) {
	benchmarkMascot(b, func(m *Mascot) {
		m.SetActive(false)
	})
}

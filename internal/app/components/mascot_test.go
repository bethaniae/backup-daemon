package components

import (
	"testing"
	"time"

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

func mascotBenchView(m *Mascot) func(c *ui.Context) {
	return func(c *ui.Context) {
		ui.Column(c).Fill().Padding(16).Gap(8).Children(func() {
			ui.Text(c, "Backup Manager").FontSize(18).Bold()
			for i := 0; i < 16; i++ {
				ui.Row(c).Height(24).Fill().Draw(func(p *ui.Painter, r ui.Rect) {
					p.Fill(r, ui.RGB(30, 40, 50), 0)
				})
			}
			ui.Text(c, "Recent runs: success, failure, duration, bytes added")
			ui.Spacer(c)
			m.MascotView(c)
		})
	}
}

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
	if tt.FramePending() {
		t.Fatal("an idle duck asks for another frame before its animation changes")
	}

	// The idle loop changes frame every frameIdle.
	frame := m.frame
	tt.Advance(frameIdle - 2*time.Millisecond)
	if m.frame != frame {
		t.Fatal("the duck changed frame before it was due")
	}
	tt.Advance(4 * time.Millisecond)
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

	tt.Frame()
	if !tt.FramePending() {
		t.Fatal("a walking duck did not ask for another frame")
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

	tt.Frame()
	if tt.FramePending() {
		t.Fatal("an inactive duck asked for another frame")
	}
}

// countPaints advances the tester in small steps and counts the frames the
// mascot actually painted, from the time its Draw callback last advanced.
func countPaints(tt *ui.Tester, m *Mascot, d time.Duration) int {
	const step = 5 * time.Millisecond
	paints := 0
	var last time.Time
	for elapsed := time.Duration(0); elapsed < d; elapsed += step {
		tt.Advance(step)
		if !m.lastPaint.Equal(last) {
			last = m.lastPaint
			paints++
		}
	}
	return paints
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
	m.lastPaint = time.Time{}

	paints := countPaints(tt, m, 3*time.Second)
	if want := int(3 * time.Second / frameIdle); paints < want-2 || paints > want+2 {
		t.Fatalf("idle painted %d frames in 3s, want about %d", paints, want)
	}
}

// TestMascotWalkingFrameCount checks that walking keeps painting, unlike
// an idle duck. The Tester has no display refresh rate, so MyGo cannot
// pace AnimationFrameRate to 20 fps and paints at its 60 Hz fallback.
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
	tt.Frame()
	m.lastPaint = time.Time{}

	paints := countPaints(tt, m, time.Second)
	if paints < 2*int(walkFPS) {
		t.Fatalf("walking painted %d frames in 1s, want at least %d", paints, 2*walkFPS)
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

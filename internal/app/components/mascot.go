package components

import (
	"math/rand/v2"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/bethaniae/backup-daemon/internal/app/styles"
)

const (
	frameSize   = 32
	framesIdle  = 2
	framesWalk  = 6
	rowIdle     = 0
	rowWalk     = 1
	renderScale = 2
	charSize    = frameSize * renderScale

	frameIdle = 180 * time.Millisecond
	frameWalk = 110 * time.Millisecond
	walkFPS   = 20
	pxPerSec  = 75.0
	idleMin   = 1400 * time.Millisecond
	idleMax   = 2600 * time.Millisecond
)

// mascot is the duck's state machine, translated from AnimatedMascot.
type Mascot struct {
	sheet *ui.Bitmap

	x, target, width  float32
	direction, facing float64

	walking  bool
	row      int
	frame    int
	frameAge time.Duration
	idleLeft time.Duration

	initialized bool
	last        time.Time
	lastPaint   time.Time
	active      bool
}

func NewMascot(sheet *ui.Bitmap) *Mascot {
	sheet.Pixelated()
	return &Mascot{sheet: sheet, facing: 1, direction: 1}
}

func (m *Mascot) Active() bool {
	return m.active
}

func (m *Mascot) SetActive(active bool) {
	m.active = active
}

func (m *Mascot) advance(now time.Time, width float32) {
	m.setWidth(width)

	if m.last.IsZero() {
		m.last = now
		m.startIdle()
		return
	}
	dt := now.Sub(m.last)
	m.last = now
	if dt < 0 {
		dt = 0
	}
	if dt > 200*time.Millisecond {
		dt = 200 * time.Millisecond
	}

	if m.walking {
		m.frameAge += dt
		for m.frameAge >= frameWalk {
			m.frameAge -= frameWalk
			m.advanceFrame()
		}
		m.x += float32(m.direction * pxPerSec * dt.Seconds())
		if (m.direction > 0 && m.x >= m.target) || (m.direction < 0 && m.x <= m.target) {
			m.x = m.target
			m.startIdle()
		}
		return
	}

	m.frameAge += dt
	for m.frameAge >= frameIdle {
		m.frameAge -= frameIdle
		m.advanceFrame()
	}
	m.idleLeft -= dt
	if m.idleLeft <= 0 {
		m.startWalking()
	}
}

func (m *Mascot) setWidth(width float32) {
	if width < charSize {
		width = charSize
	}
	m.width = width
	maxX := width - charSize
	if !m.initialized {
		m.initialized = true
		m.x = 0
		m.target = maxX
		m.startIdle()
		return
	}
	if m.x < 0 {
		m.x = 0
	}
	if m.x > maxX {
		m.x = maxX
	}
	if m.walking {
		if m.target < 0 {
			m.target = 0
		}
		if m.target > maxX {
			m.target = maxX
		}
		if (m.direction > 0 && m.x >= m.target) || (m.direction < 0 && m.x <= m.target) {
			m.x = m.target
			m.startIdle()
		}
	}
}

func (m *Mascot) startIdle() {
	m.row = rowIdle
	m.walking = false
	m.idleLeft = idleMin + time.Duration(rand.Float64()*float64(idleMax-idleMin))
	m.frame = 0
	m.frameAge = 0
}

func (m *Mascot) startWalking() {
	maxX := m.width - charSize
	margin := float32(charSize) * 0.75
	lo, hi := margin, maxX-margin
	if hi < lo {
		hi = lo
	}
	step := float32(180)
	if m.width*0.15 < step {
		step = m.width * 0.15
	}
	target := lo + rand.Float32()*(hi-lo)
	for i := 0; i < 8; i++ {
		t := lo + rand.Float32()*(hi-lo)
		if absf(t-m.x) >= step {
			target = t
			break
		}
	}
	m.target = target
	if m.target > m.x {
		m.direction = 1
	} else {
		m.direction = -1
	}
	if m.direction != m.facing {
		m.facing = m.direction
	}
	m.row = rowWalk
	m.walking = true
	m.frame = 0
	m.frameAge = 0
}

func (m *Mascot) advanceFrame() {
	count := framesIdle
	if m.row == rowWalk {
		count = framesWalk
	}
	m.frame = (m.frame + 1) % count
}

// schedule asks for the next frame the duck needs. Walking moves every
// frame, so it asks for the painter's animation frame rate. Idle only
// changes when its two-frame loop advances, or when it starts walking, so
// it asks for exactly that later frame instead of repainting 20 times a
// second for no visible difference.
func (m *Mascot) schedule(p *ui.Painter) {
	if m.walking {
		p.AnimationFrameRate(walkFPS)
		return
	}
	next := frameIdle - m.frameAge
	if m.idleLeft < next {
		next = m.idleLeft
	}
	if next < time.Millisecond {
		next = time.Millisecond
	}
	p.RepaintAfter(next)
}

func (m *Mascot) MascotView() {
	// The animation advances in Draw, not in the view: painter frames
	// repaint without rebuilding or laying out the window.
	reduce := ui.Untrack(func() bool { return ui.Current().Preferences().ReduceMotion })
	// Animate only while this window has the keyboard. The ducky is a
	// decoration; a background tray window draws nothing and costs no CPU.
	animate := !reduce
	ui.Box().Style(styles.Mascot).Draw(func(p *ui.Painter, r ui.Rect) {
		if m.sheet == nil {
			return
		}
		col, row := 0, rowIdle
		if animate {
			now := p.Now()
			// Draw may run more than once for one frame; advance only when
			// the clock moved.
			if m.lastPaint.IsZero() || now.Sub(m.lastPaint) >= time.Millisecond {
				m.advance(now, r.W)
				m.lastPaint = now
			}
			if m.active {
				m.schedule(p)
			}
			col, row = m.frame, m.row
		} else {
			m.setWidth(r.W)
		}
		src := ui.Rect{X: float32(col * frameSize), Y: float32(row * frameSize), W: frameSize, H: frameSize}
		x := r.X + m.x
		if x > r.X+r.W-charSize {
			x = r.X + r.W - charSize
		}
		if x < r.X {
			x = r.X
		}
		dst := ui.Rect{X: x, Y: r.Y + r.H - charSize, W: charSize, H: charSize}
		p.ImageRegion(m.sheet, src, dst, ui.ImageOptions{FlipX: m.facing < 0})
	})
}

func absf(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

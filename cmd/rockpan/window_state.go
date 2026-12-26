package main

import "encoding/json"

const (
	prefKeyWindowBounds = "desktop_window_bounds_v1"

	defaultWindowWidth  int32 = 1240
	defaultWindowHeight int32 = 760
	minWindowWidth      int32 = 860
	minWindowHeight     int32 = 560
	miniWindowWidth     int32 = 356
	miniWindowHeight    int32 = 176
)

type windowBounds struct {
	X         int32 `json:"x"`
	Y         int32 `json:"y"`
	Width     int32 `json:"width"`
	Height    int32 `json:"height"`
	HasPos    bool  `json:"has_pos"`
	Maximized bool  `json:"maximized"`
}

type rect32 struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
}

func parseWindowBounds(raw string) (windowBounds, bool) {
	if raw == "" {
		return windowBounds{}, false
	}
	var b windowBounds
	if err := json.Unmarshal([]byte(raw), &b); err != nil {
		return windowBounds{}, false
	}
	if b.Width <= 0 || b.Height <= 0 {
		return windowBounds{}, false
	}
	return b, true
}

func marshalWindowBounds(b windowBounds) string {
	data, err := json.Marshal(b)
	if err != nil {
		return ""
	}
	return string(data)
}

func clampWindowBounds(b windowBounds, workArea rect32) windowBounds {
	workW := workArea.Right - workArea.Left
	workH := workArea.Bottom - workArea.Top
	if workW <= 0 || workH <= 0 {
		return windowBounds{
			Width:     defaultWindowWidth,
			Height:    defaultWindowHeight,
			HasPos:    false,
			Maximized: b.Maximized,
		}
	}

	minW := minWindowWidth
	if minW > workW {
		minW = workW
	}
	minH := minWindowHeight
	if minH > workH {
		minH = workH
	}

	w := b.Width
	if w <= 0 {
		w = defaultWindowWidth
	}
	if w < minW {
		w = minW
	}
	if w > workW {
		w = workW
	}

	h := b.Height
	if h <= 0 {
		h = defaultWindowHeight
	}
	if h < minH {
		h = minH
	}
	if h > workH {
		h = workH
	}

	out := windowBounds{
		Width:     w,
		Height:    h,
		HasPos:    true,
		Maximized: b.Maximized,
	}

	if !b.HasPos {
		out.X = workArea.Left + (workW-w)/2
		out.Y = workArea.Top + (workH-h)/2
		return out
	}

	x := b.X
	maxX := workArea.Right - w
	if x < workArea.Left {
		x = workArea.Left
	}
	if x > maxX {
		x = maxX
	}

	y := b.Y
	maxY := workArea.Bottom - h
	if y < workArea.Top {
		y = workArea.Top
	}
	if y > maxY {
		y = maxY
	}

	out.X = x
	out.Y = y
	return out
}

func scaleWindowDIP(dip int32, dpi uint32) int32 {
	if dpi < 96 {
		dpi = 96
	}
	return int32((int64(dip)*int64(dpi) + 48) / 96)
}

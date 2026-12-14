package noteapplint

import (
	"math"
	"regexp"
	"strconv"
	"strings"
)

var cssDeclRe = regexp.MustCompile(`(?i)(?:^|;)\s*(color|background(?:-color)?)\s*:\s*([^;]+)`)

// lowContrast reports the contrast ratio of an inline style that sets both a
// color and a background and the ratio is under 4.5:1. Only hex colors and
// white/black are understood; anything else is not judged.
func lowContrast(style string) (float64, bool) {
	var fg, bg *[3]float64
	for _, m := range cssDeclRe.FindAllStringSubmatch(style, -1) {
		c, ok := parseColor(strings.TrimSpace(m[2]))
		if !ok {
			continue
		}
		if strings.EqualFold(m[1], "color") {
			fg = &c
		} else {
			bg = &c
		}
	}
	if fg == nil || bg == nil {
		return 0, false
	}
	l1, l2 := luminance(*fg), luminance(*bg)
	if l1 < l2 {
		l1, l2 = l2, l1
	}
	ratio := (l1 + 0.05) / (l2 + 0.05)
	return ratio, ratio < 4.5
}

func parseColor(v string) ([3]float64, bool) {
	v = strings.ToLower(strings.TrimSpace(strings.TrimSuffix(strings.ToLower(v), "!important")))
	switch v {
	case "white":
		return [3]float64{255, 255, 255}, true
	case "black":
		return [3]float64{0, 0, 0}, true
	}
	if !strings.HasPrefix(v, "#") {
		return [3]float64{}, false
	}
	h := v[1:]
	if len(h) == 3 {
		h = string([]byte{h[0], h[0], h[1], h[1], h[2], h[2]})
	}
	if len(h) != 6 {
		return [3]float64{}, false
	}
	var out [3]float64
	for i := 0; i < 3; i++ {
		n, err := strconv.ParseUint(h[i*2:i*2+2], 16, 8)
		if err != nil {
			return out, false
		}
		out[i] = float64(n)
	}
	return out, true
}

func luminance(c [3]float64) float64 {
	f := func(v float64) float64 {
		v /= 255
		if v <= 0.03928 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	return 0.2126*f(c[0]) + 0.7152*f(c[1]) + 0.0722*f(c[2])
}

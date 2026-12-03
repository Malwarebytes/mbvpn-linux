package cmd

import (
	"fmt"
	"image/color"
	"math"
	"testing"

	"charm.land/lipgloss/v2"
)

func TestBrandColorScheme(t *testing.T) {
	for _, tt := range []struct {
		name, base, title, codeblock, muted string
		dark                                bool
	}{
		{"light", "#001b4d", "#0059ff", "#f2f4ff", "#5a5b72", false},
		{"dark", "#f2f4ff", "#6baeff", "#1f222d", "#9d9bb0", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			scheme := brandColorScheme(lipgloss.LightDark(tt.dark))
			for name, pair := range map[string]struct {
				got  color.Color
				want string
			}{
				"base": {scheme.Base, tt.base}, "title": {scheme.Title, tt.title},
				"codeblock": {scheme.Codeblock, tt.codeblock}, "muted": {scheme.Comment, tt.muted},
			} {
				r, g, b, _ := pair.got.RGBA()
				if got := fmt.Sprintf("#%02x%02x%02x", r>>8, g>>8, b>>8); got != pair.want {
					t.Errorf("%s = %s, want %s", name, got, pair.want)
				}
			}
			for name, foreground := range map[string]color.Color{
				"base": scheme.Base, "program": scheme.Program, "command": scheme.Command,
				"flag": scheme.Flag, "argument": scheme.Argument, "comment": scheme.Comment,
				"dimmed argument": scheme.DimmedArgument, "quoted string": scheme.QuotedString,
			} {
				if ratio := contrastRatio(foreground, scheme.Codeblock); ratio < 4.5 {
					t.Errorf("%s on codeblock has contrast %.2f, want at least 4.5", name, ratio)
				}
			}
			if ratio := contrastRatio(scheme.ErrorHeader[0], scheme.ErrorHeader[1]); ratio < 4.5 {
				t.Errorf("error header has contrast %.2f, want at least 4.5", ratio)
			}
		})
	}
}

func contrastRatio(a, b color.Color) float64 {
	luminance := func(c color.Color) float64 {
		r, g, b, _ := c.RGBA()
		linear := func(v uint32) float64 {
			x := float64(v) / 65535
			if x <= 0.04045 {
				return x / 12.92
			}
			return math.Pow((x+0.055)/1.055, 2.4)
		}
		return 0.2126*linear(r) + 0.7152*linear(g) + 0.0722*linear(b)
	}
	x, y := luminance(a), luminance(b)
	return (math.Max(x, y) + 0.05) / (math.Min(x, y) + 0.05)
}

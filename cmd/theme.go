package cmd

import (
	"image/color"

	"charm.land/fang/v2"
	"charm.land/lipgloss/v2"
)

func brandColorScheme(c lipgloss.LightDarkFunc) fang.ColorScheme {
	base := c(lipgloss.Color("#001B4D"), lipgloss.Color("#F2F4FF"))
	brand := c(lipgloss.Color("#0059FF"), lipgloss.Color("#6BAEFF"))
	muted := c(lipgloss.Color("#5A5B72"), lipgloss.Color("#9D9BB0"))
	accent := c(lipgloss.Color("#003699"), lipgloss.Color("#ADD6FF"))
	return fang.ColorScheme{
		Base:           base,
		Title:          brand,
		Description:    base,
		Codeblock:      c(lipgloss.Color("#F2F4FF"), lipgloss.Color("#1F222D")),
		Program:        brand,
		DimmedArgument: muted,
		Comment:        muted,
		Flag:           brand,
		FlagDefault:    muted,
		Command:        accent,
		QuotedString:   accent,
		Argument:       base,
		Help:           base,
		Dash:           base,
		ErrorHeader:    [2]color.Color{lipgloss.Color("#FFFFFF"), lipgloss.Color("#DD0129")},
		ErrorDetails:   base,
	}
}

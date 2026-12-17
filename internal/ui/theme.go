package ui

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"
)

// Catppuccin Mocha.
var (
	crust    = rgb(0x11, 0x11, 0x1b)
	mantle   = rgb(0x18, 0x18, 0x25)
	base     = rgb(0x1e, 0x1e, 0x2e)
	surface0 = rgb(0x31, 0x32, 0x44)
	surface1 = rgb(0x45, 0x47, 0x5a)
	surface2 = rgb(0x58, 0x5b, 0x70)
	overlay0 = rgb(0x6c, 0x70, 0x86)
	overlay1 = rgb(0x7f, 0x84, 0x9c)
	subtext0 = rgb(0xa6, 0xad, 0xc8)
	subtext1 = rgb(0xba, 0xc2, 0xde)
	text     = rgb(0xcd, 0xd6, 0xf4)
	green    = rgb(0xa6, 0xe3, 0xa1)
	red      = rgb(0xf3, 0x8b, 0xa8)
	yellow   = rgb(0xf9, 0xe2, 0xaf)
	blue     = rgb(0x89, 0xb4, 0xfa)
	peach    = rgb(0xfa, 0xb3, 0x87)
	selected = rgb(0x39, 0x44, 0x61)
)

func rgb(r, g, b uint8) color.NRGBA { return color.NRGBA{R: r, G: g, B: b, A: 0xff} }

// mocha is a dark-only theme; everything it doesn't set comes from Fyne's.
type mocha struct{}

var colors = map[fyne.ThemeColorName]color.Color{
	theme.ColorNameBackground:          base,
	theme.ColorNameForeground:          text,
	theme.ColorNameButton:              surface0,
	theme.ColorNameDisabledButton:      mantle,
	theme.ColorNameDisabled:            overlay0,
	theme.ColorNamePlaceHolder:         overlay0,
	theme.ColorNameInputBackground:     crust,
	theme.ColorNameInputBorder:         surface1,
	theme.ColorNamePrimary:             blue,
	theme.ColorNameFocus:               blue,
	theme.ColorNameHover:               surface1,
	theme.ColorNamePressed:             surface2,
	theme.ColorNameSelection:           selected,
	theme.ColorNameSeparator:           surface0,
	theme.ColorNameScrollBar:           surface2,
	theme.ColorNameShadow:              color.NRGBA{A: 0x66},
	theme.ColorNameMenuBackground:      mantle,
	theme.ColorNameOverlayBackground:   mantle,
	theme.ColorNameHeaderBackground:    mantle,
	theme.ColorNameError:               red,
	theme.ColorNameSuccess:             green,
	theme.ColorNameWarning:             yellow,
	theme.ColorNameForegroundOnPrimary: crust,
	theme.ColorNameForegroundOnSuccess: crust,
	theme.ColorNameForegroundOnError:   crust,
	theme.ColorNameForegroundOnWarning: crust,
}

func (mocha) Color(n fyne.ThemeColorName, _ fyne.ThemeVariant) color.Color {
	if c, ok := colors[n]; ok {
		return c
	}
	return theme.DefaultTheme().Color(n, theme.VariantDark)
}

func (mocha) Font(s fyne.TextStyle) fyne.Resource     { return theme.DefaultTheme().Font(s) }
func (mocha) Icon(n fyne.ThemeIconName) fyne.Resource { return theme.DefaultTheme().Icon(n) }

func (mocha) Size(n fyne.ThemeSizeName) float32 {
	switch n {
	case theme.SizeNameInputRadius, theme.SizeNameSelectionRadius:
		return 8
	case theme.SizeNameText:
		return 13
	}
	return theme.DefaultTheme().Size(n)
}

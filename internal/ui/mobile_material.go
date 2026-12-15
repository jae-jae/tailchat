package ui

import (
	"github.com/egoist/mygo/plugins/glass"
	mygoui "github.com/egoist/mygo/ui"
)

// frostedBlurMaterial renders an Android-style frosted translucent backdrop blur
// with a subtle tint overlay, without iOS Liquid Glass lens refraction.
type frostedBlurMaterial struct {
	blur glass.Blur
	tint mygoui.Color
}

func (m frostedBlurMaterial) PaintMaterial(p *mygoui.Painter, box mygoui.Rect, radii [4]float32) {
	m.blur.PaintMaterial(p, box, radii)
	if m.tint.A > 0 && !p.Preferences().ReduceTransparency {
		p.FillRadii(box, radii, m.tint)
	}
}

func (m frostedBlurMaterial) String() string {
	return m.blur.String() + " frosted"
}

// mobileChromeCanvasBg returns the clean full-bleed mobile canvas background color.
func (a *App) mobileChromeCanvasBg(p *zenPalette) mygoui.Color {
	if p != nil && p.Dark {
		return mygoui.Hex("#06070A")
	}
	return mygoui.Hex("#F4F5F7")
}

// applyMobileChrome styles floating mobile bars, pills, and orbs with platform-adaptive material:
//   - iOS: Liquid Glass (glass.Regular with controlled clarity + subtle tint so foreground
//     icons & input text remain 100% legible over bright chat bubbles while preserving optical
//     bezel refraction and specular hairline rim).
//   - Android: frosted translucent backdrop blur (glass.Blur + translucent tint + 1px hairline border).
func (a *App) applyMobileChrome(el mygoui.Element, p *zenPalette, radius float32, interactive bool) mygoui.Element {
	dark := p != nil && p.Dark
	if a.resolvedMobileStyle() == MobileStyleIOSGlass {
		tint := mygoui.RGBA(255, 255, 255, 0.24)
		if dark {
			tint = mygoui.RGBA(18, 24, 38, 0.36)
		}
		return el.Radius(radius).Material(glass.Glass{
			Style:       glass.Regular,
			Tint:        tint,
			Interactive: interactive,
			Clarity:     0.30,
		})
	}

	tint := mygoui.RGBA(255, 255, 255, 0.78)
	border := mygoui.RGBA(15, 23, 42, 0.08)
	shadow := mygoui.RGBA(15, 23, 42, 0.08)
	if dark {
		tint = mygoui.RGBA(22, 28, 42, 0.82)
		border = mygoui.RGBA(255, 255, 255, 0.12)
		shadow = mygoui.RGBA(2, 6, 23, 0.42)
	}
	if interactive && el.Pressed() {
		if dark {
			tint = mygoui.RGBA(34, 42, 62, 0.88)
			border = mygoui.RGBA(255, 255, 255, 0.18)
		} else {
			tint = mygoui.RGBA(241, 245, 249, 0.90)
			border = mygoui.RGBA(15, 23, 42, 0.13)
		}
	}

	return el.
		Radius(radius).
		Material(frostedBlurMaterial{
			blur: glass.Blur{Radius: 16},
			tint: tint,
		}).
		Border(1, border).
		Shadow(0, 4, 16, 0, shadow)
}

// applyMobilePopoverGlass styles a floating popover menu (such as the composer "+"
// attachment menu) with elevated translucent Liquid Glass on iOS and frosted glass on Android.
func (a *App) applyMobilePopoverGlass(el mygoui.Element, p *zenPalette, radius float32) mygoui.Element {
	dark := p != nil && p.Dark
	if a.resolvedMobileStyle() == MobileStyleIOSGlass {
		tint := mygoui.RGBA(255, 255, 255, 0.72)
		border := mygoui.RGBA(255, 255, 255, 0.55)
		shadow := mygoui.RGBA(15, 23, 42, 0.14)
		if dark {
			tint = mygoui.RGBA(28, 34, 48, 0.76)
			border = mygoui.RGBA(255, 255, 255, 0.14)
			shadow = mygoui.RGBA(0, 0, 0, 0.48)
		}
		return el.
			Radius(radius).
			Material(glass.Glass{
				Style:       glass.Regular,
				Tint:        tint,
				Interactive: false,
				Clarity:     0.22,
			}).
			Border(1, border).
			Shadow(0, 12, 32, 0, shadow)
	}

	tint := mygoui.RGBA(255, 255, 255, 0.92)
	border := mygoui.RGBA(15, 23, 42, 0.08)
	shadow := mygoui.RGBA(15, 23, 42, 0.16)
	if dark {
		tint = mygoui.RGBA(28, 34, 48, 0.92)
		border = mygoui.RGBA(255, 255, 255, 0.12)
		shadow = mygoui.RGBA(0, 0, 0, 0.50)
	}
	return el.
		Radius(radius).
		Material(frostedBlurMaterial{
			blur: glass.Blur{Radius: 22},
			tint: tint,
		}).
		Border(1, border).
		Shadow(0, 12, 32, 0, shadow)
}

// renderMobileScrollEdge draws a smooth progressive canvas fade under the status bar / top
// navigation bar (or home indicator) so scrolling messages softly fade out before touching the
// status bar clock, Dynamic Island, or floating controls.
func (a *App) renderMobileScrollEdge(c *mygoui.Context, p *zenPalette, top bool, height float32) {
	if height <= 0 {
		return
	}
	edge := mygoui.Box(c).
		Absolute().
		Left(0).
		Right(0).
		Height(height).
		PassThrough()
	if top {
		edge.Top(0)
	} else {
		edge.Bottom(0)
	}

	bg := a.mobileChromeCanvasBg(p)
	angle := float32(180)
	if !top {
		angle = 0
	}
	edge.LinearGradient(mygoui.LinearGradient{
		Angle: angle,
		Stops: []mygoui.GradientStop{
			{At: 0.00, Color: bg},
			{At: 0.72, Color: bg.Alpha(0.96)},
			{At: 0.88, Color: bg.Alpha(0.58)},
			{At: 1.00, Color: bg.Alpha(0)},
		},
	})
}

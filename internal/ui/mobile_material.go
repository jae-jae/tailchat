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
// iOS 26 Clear Liquid Glass (transparent lens refraction + specular rim, zero milky frosting)
// on MobileStyleIOSGlass, and frosted backdrop blur on MobileStyleAndroidFrosted.
func (a *App) applyMobileChrome(el mygoui.Element, p *zenPalette, radius float32, interactive bool) mygoui.Element {
	if a.resolvedMobileStyle() == MobileStyleIOSGlass {
		return el.Radius(radius).Material(glass.Glass{
			Style:       glass.Clear,
			Interactive: interactive,
		})
	}

	dark := p != nil && p.Dark
	tint := mygoui.RGBA(255, 255, 255, 0.74)
	border := mygoui.RGBA(15, 23, 42, 0.08)
	shadow := mygoui.RGBA(15, 23, 42, 0.08)
	if dark {
		tint = mygoui.RGBA(22, 28, 42, 0.78)
		border = mygoui.RGBA(255, 255, 255, 0.12)
		shadow = mygoui.RGBA(2, 6, 23, 0.42)
	}
	if interactive && el.Pressed() {
		if dark {
			tint = mygoui.RGBA(34, 42, 62, 0.86)
			border = mygoui.RGBA(255, 255, 255, 0.18)
		} else {
			tint = mygoui.RGBA(241, 245, 249, 0.88)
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

// renderMobileScrollEdge draws a platform-adaptive progressive scroll-edge fade under floating top or bottom chrome.
func (a *App) renderMobileScrollEdge(c *mygoui.Context, p *zenPalette, top bool, height float32) {
	if height <= 0 {
		return
	}
	// On iOS Liquid Glass, let scrolling bubbles and photos pass directly under the Clear
	// glass chrome (and native UIKit UITabBar) without an 85% opaque veil so optical lens
	// refraction stays vividly visible.
	if a.resolvedMobileStyle() == MobileStyleIOSGlass {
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

	angle := float32(180)
	if !top {
		angle = 0
	}
	edge.Material(glass.Blur{
		Radius: 10,
		Mask: &mygoui.LinearGradient{
			From:  mygoui.RGB(0, 0, 0),
			To:    mygoui.Transparent,
			Angle: angle,
		},
	})
}

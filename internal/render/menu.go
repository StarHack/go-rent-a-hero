package render

import (
	"strings"

	"github.com/jupiterrider/purego-sdl3/sdl"
)

const (
	menuTextLineHeight = 12

	menuConfirmMessageX = 325
	menuConfirmMessageY = 210

	menuConfirmYesTextX = 390
	menuConfirmYesTextY = 275
	menuConfirmNoTextX  = 490
	menuConfirmNoTextY  = 275

	menuConfirmYesHitX1 = 365
	menuConfirmYesHitY1 = 250
	menuConfirmYesHitX2 = 445
	menuConfirmYesHitY2 = 310

	menuConfirmNoHitX1 = 465
	menuConfirmNoHitY1 = 250
	menuConfirmNoHitX2 = 555
	menuConfirmNoHitY2 = 310

	menuButtonTextR = 160
	menuButtonTextG = 160
	menuButtonTextB = 160

	menuButtonHoverTextR = 255
	menuButtonHoverTextG = 255
	menuButtonHoverTextB = 255
)

// MenuConfirmButton identifies which yes/no control the pointer is over.
type MenuConfirmButton int

const (
	MenuConfirmButtonNone MenuConfirmButton = iota
	MenuConfirmButtonYes
	MenuConfirmButtonNo
)

func pointInMenuRect(x, y float32, x1, y1, x2, y2 int) bool {
	return x >= float32(x1) && x <= float32(x2) && y >= float32(y1) && y <= float32(y2)
}

// MenuConfirmHitTest returns which confirmation button contains logical
// point (x, y), matching the hit boxes used for new-game and quit prompts.
func MenuConfirmHitTest(x, y float32) MenuConfirmButton {
	if pointInMenuRect(x, y, menuConfirmYesHitX1, menuConfirmYesHitY1, menuConfirmYesHitX2, menuConfirmYesHitY2) {
		return MenuConfirmButtonYes
	}
	if pointInMenuRect(x, y, menuConfirmNoHitX1, menuConfirmNoHitY1, menuConfirmNoHitX2, menuConfirmNoHitY2) {
		return MenuConfirmButtonNo
	}
	return MenuConfirmButtonNone
}

func (r *Renderer) DrawMenuText(text string, x, y float32) {
	r.DrawMenuTextColor(text, x, y, 255, 255, 255)
}

func (r *Renderer) DrawMenuTextColor(text string, x, y float32, red, green, blue uint8) {
	sdl.SetRenderDrawColor(r.renderer, red, green, blue, 255)
	for i, line := range strings.Split(text, "\n") {
		renderDebugTextExtended(r.renderer, x, y+float32(i*menuTextLineHeight), line)
	}
}

func (r *Renderer) drawMenuConfirmButton(label string, x, y float32, hovered bool) {
	if hovered {
		r.DrawMenuTextColor(label, x, y, menuButtonHoverTextR, menuButtonHoverTextG, menuButtonHoverTextB)
		return
	}
	r.DrawMenuTextColor(label, x, y, menuButtonTextR, menuButtonTextG, menuButtonTextB)
}

// DrawMenuConfirmDialog draws the shared new-game / quit confirmation
// layout. yesLabel and noLabel are highlighted when the pointer hovers their
// hit boxes.
func (r *Renderer) DrawMenuConfirmDialog(message, yesLabel, noLabel string, mouseX, mouseY float32) {
	r.DrawMenuText(message, menuConfirmMessageX, menuConfirmMessageY)
	hover := MenuConfirmHitTest(mouseX, mouseY)
	r.drawMenuConfirmButton(yesLabel, menuConfirmYesTextX, menuConfirmYesTextY, hover == MenuConfirmButtonYes)
	r.drawMenuConfirmButton(noLabel, menuConfirmNoTextX, menuConfirmNoTextY, hover == MenuConfirmButtonNo)
}

func (r *Renderer) DrawMenuSelection(x1, y1, x2, y2 int) {
	if x1 > x2 {
		x1, x2 = x2, x1
	}
	if y1 > y2 {
		y1, y2 = y2, y1
	}
	sdl.SetRenderDrawColor(r.renderer, 255, 255, 255, 255)
	rect := sdl.FRect{X: float32(x1), Y: float32(y1), W: float32(x2 - x1), H: float32(y2 - y1)}
	sdl.RenderRect(r.renderer, &rect)
}

// MenuPointerLogical returns the mouse position in logical coordinates.
func (r *Renderer) MenuPointerLogical() (float32, float32) {
	var windowX, windowY float32
	sdl.GetMouseState(&windowX, &windowY)
	return r.WindowToLogical(windowX, windowY)
}

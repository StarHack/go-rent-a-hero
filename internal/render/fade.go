package render

import (
	"fmt"
	"unsafe"

	"github.com/jupiterrider/purego-sdl3/sdl"
)

// SnapshotLogicalFrame copies the current render target (the composed frame
// still on screen before the next DrawScene Clear) into a texture at logical
// resolution. Callers should invoke this at the start of a draw pass, before
// clearing or redrawing, when beginning a scene-transition fade.
func (r *Renderer) SnapshotLogicalFrame() (*sdl.Texture, error) {
	rect := sdl.Rect{X: 0, Y: 0, W: LogicalWidth, H: LogicalHeight}
	surface := sdl.RenderReadPixels(r.renderer, &rect)
	if surface == nil {
		return nil, fmt.Errorf("render: RenderReadPixels: %s", sdl.GetError())
	}
	defer sdl.DestroySurface(surface)

	converted := sdl.ConvertSurface(surface, sdl.PixelFormatRGBA32)
	if converted == nil {
		return nil, fmt.Errorf("render: ConvertSurface: %s", sdl.GetError())
	}
	defer sdl.DestroySurface(converted)

	w, h, pitch := int(converted.W), int(converted.H), int(converted.Pitch)
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("render: snapshot size %dx%d", w, h)
	}

	src := unsafe.Slice((*byte)(converted.Pixels), pitch*h)
	pixels := make([]byte, w*h*4)
	for y := range h {
		copy(pixels[y*w*4:(y+1)*w*4], src[y*pitch:y*pitch+w*4])
	}

	tex := sdl.CreateTexture(r.renderer, sdl.PixelFormatRGBA32, sdl.TextureAccessStatic, int32(w), int32(h))
	if tex == nil {
		return nil, fmt.Errorf("render: CreateTexture: %s", sdl.GetError())
	}
	sdl.SetTextureScaleMode(tex, sdl.ScaleModeNearest)
	sdl.SetTextureBlendMode(tex, sdl.BlendModeBlend)

	if !sdl.UpdateTexture(tex, nil, unsafe.Pointer(&pixels[0]), int32(w*4)) {
		sdl.DestroyTexture(tex)
		return nil, fmt.Errorf("render: UpdateTexture: %s", sdl.GetError())
	}
	return tex, nil
}

// DrawFadeSnapshot fills the logical screen with a prior SnapshotLogicalFrame
// capture.
func (r *Renderer) DrawFadeSnapshot(tex *sdl.Texture) error {
	if tex == nil {
		return nil
	}
	r.Clear(0, 0, 0, 255)
	dst := sdl.FRect{X: 0, Y: 0, W: LogicalWidth, H: LogicalHeight}
	sdl.RenderTexture(r.renderer, tex, nil, &dst)
	return nil
}

// DestroyFadeSnapshot releases a snapshot texture from SnapshotLogicalFrame.
func DestroyFadeSnapshot(tex *sdl.Texture) {
	if tex != nil {
		sdl.DestroyTexture(tex)
	}
}

package render

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"math"
	"slices"
	"sync"

	"github.com/fogleman/gg"
	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
	"golang.org/x/image/draw"
	"golang.org/x/image/font/opentype"
	_ "golang.org/x/image/webp"
)

// Be Vietnam Pro Bold covers the Vietnamese text used on Scout cards.
// https://github.com/google/fonts/tree/beb9d301cb48781efa4443109be639bd0615ab8c/ofl/bevietnampro
//
//go:embed fonts/BeVietnamPro-Bold.ttf
var boldTTF []byte

//go:embed fonts/OFL.txt
var FontLicense string

type Renderer struct {
	font          *opentype.Font
	slots         chan struct{}
	mu            sync.Mutex
	gradients     map[image.Point]*image.RGBA
	backgrounds   map[image.Point]*image.RGBA
	portraits     map[portraitKey]*image.RGBA
	portraitBytes int
	pngBuffers    encoderBuffers
}

// PNG's compression scratch buffers are large. Reuse at most one per worker;
// the channel bounds retained memory even after a burst of rendering jobs.
type encoderBuffers chan *png.EncoderBuffer

// png.EncoderBuffer retains its previous writer and image. Detach their large
// backing storage after Encode while preserving the RGBA fast path.
type encodingTarget struct{ buffer *bytes.Buffer }

func (w *encodingTarget) Write(p []byte) (int, error)       { return w.buffer.Write(p) }
func (w *encodingTarget) WriteString(s string) (int, error) { return w.buffer.WriteString(s) }

func (p encoderBuffers) Get() *png.EncoderBuffer {
	select {
	case buffer := <-p:
		return buffer
	default:
		return new(png.EncoderBuffer)
	}
}
func (p encoderBuffers) Put(buffer *png.EncoderBuffer) {
	select {
	case p <- buffer:
	default:
	}
}

type portraitKey struct {
	Name   string
	Digest [32]byte
	Size   image.Point
}

func New(workers int) (*Renderer, error) {
	if workers < 1 {
		return nil, errors.New("image workers phải dương")
	}
	f, err := opentype.Parse(boldTTF)
	if err != nil {
		return nil, err
	}
	return &Renderer{font: f, slots: make(chan struct{}, workers), gradients: map[image.Point]*image.RGBA{}, backgrounds: map[image.Point]*image.RGBA{}, portraits: map[portraitKey]*image.RGBA{}, pngBuffers: make(encoderBuffers, workers)}, nil
}
func (r *Renderer) acquire(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case r.slots <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (r *Renderer) text(dc *gg.Context, s string, size, x, y float64, c string) {
	r.label(dc, s, size, x, y, c, 0)
}

func (r *Renderer) label(dc *gg.Context, s string, size, x, y float64, c string, maxWidth float64) {
	face, err := opentype.NewFace(r.font, &opentype.FaceOptions{Size: size, DPI: 72})
	if err != nil {
		return
	}
	defer face.Close()
	dc.SetFontFace(face)
	if maxWidth > 0 {
		if width, _ := dc.MeasureString(s); width > maxWidth {
			chars := []rune(s)
			for len(chars) > 0 {
				chars = chars[:len(chars)-1]
				s = string(chars) + "…"
				if width, _ := dc.MeasureString(s); width <= maxWidth {
					break
				}
			}
		}
	}
	dc.SetHexColor(c)
	dc.DrawStringAnchored(s, x, y, .5, .5)
}
func (r *Renderer) gradient(w, h int) *image.RGBA {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := image.Pt(w, h)
	if img := r.gradients[key]; img != nil {
		return img
	}
	stops := [][3]float64{{255, 95, 130}, {255, 200, 75}, {90, 235, 175}, {80, 185, 255}, {195, 115, 255}}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			t := float64(x+y) / float64(max(1, w+h-2)) * 4
			idx := min(int(t), 3)
			f := t - float64(idx)
			a, b := stops[idx], stops[idx+1]
			coverage := 1.0
			const radius = 15.0
			cx := min(max(float64(x)+.5, radius), float64(w)-radius)
			cy := min(max(float64(y)+.5, radius), float64(h)-radius)
			if dx, dy := float64(x)+.5-cx, float64(y)+.5-cy; dx != 0 && dy != 0 {
				coverage = min(1, max(0, radius+.5-math.Hypot(dx, dy)))
			}
			img.SetRGBA(x, y, color.RGBA{uint8((a[0] + (b[0]-a[0])*f) * coverage), uint8((a[1] + (b[1]-a[1])*f) * coverage), uint8((a[2] + (b[2]-a[2])*f) * coverage), uint8(255 * coverage)})
		}
	}
	if len(r.gradients) < 16 {
		r.gradients[key] = img
	}
	return img
}
func decode(raw []byte) (image.Image, error) {
	if len(raw) == 0 {
		return nil, errors.New("ảnh rỗng")
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > 16_000_000 {
		return nil, errors.New("ảnh vượt giới hạn 16 triệu pixel")
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	return img, err
}
func fit(img image.Image, w, h int) *image.RGBA {
	if w <= 0 || h <= 0 {
		return image.NewRGBA(image.Rect(0, 0, 1, 1))
	}
	b := img.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 {
		return image.NewRGBA(image.Rect(0, 0, w, h))
	}
	scale := math.Max(float64(w)/float64(b.Dx()), float64(h)/float64(b.Dy()))
	cropW, cropH := int(float64(w)/scale), int(float64(h)/scale)
	x := b.Min.X + (b.Dx()-cropW)/2
	y := b.Min.Y + int(float64(b.Dy()-cropH)*.18)
	crop := image.Rect(x, y, x+max(1, cropW), y+max(1, cropH))
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.CatmullRom.Scale(dst, dst.Bounds(), img, crop, draw.Over, nil)
	return dst
}
func (r *Renderer) thumbnail(name string, raw []byte, w, h int) (*image.RGBA, error) {
	key := portraitKey{Name: name, Digest: sha256.Sum256(raw), Size: image.Pt(w, h)}
	r.mu.Lock()
	cached := r.portraits[key]
	r.mu.Unlock()
	if cached != nil {
		return cached, nil
	}
	img, err := decode(raw)
	if err != nil {
		return nil, err
	}
	sized := fit(img, w, h)
	r.mu.Lock()
	defer r.mu.Unlock()
	if cached = r.portraits[key]; cached != nil {
		return cached, nil
	}
	if len(r.portraits) >= 64 || r.portraitBytes+len(sized.Pix) > 16<<20 {
		r.portraits = map[portraitKey]*image.RGBA{}
		r.portraitBytes = 0
	}
	r.portraits[key] = sized
	r.portraitBytes += len(sized.Pix)
	return sized, nil
}
func rect(dc *gg.Context, x, y, w, h, rad float64, c string) {
	dc.SetHexColor(c)
	dc.DrawRoundedRectangle(x, y, w, h, rad)
	dc.Fill()
}
func cloneRGBA(src *image.RGBA) *image.RGBA {
	dst := image.NewRGBA(src.Bounds())
	copy(dst.Pix, src.Pix)
	return dst
}

func (r *Renderer) background(w, h int) *gg.Context {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := image.Pt(w, h)
	if img := r.backgrounds[key]; img != nil {
		// Never hand out the cached canvas: callers draw onto it, which
		// would pollute every later render at this size (cards inherit
		// ghost pixels wherever the new image does not overpaint, and
		// output depends on render history instead of inputs).
		return gg.NewContextForImage(cloneRGBA(img))
	}
	dc := gg.NewContext(w, h)
	dc.SetHexColor("#edf6ff")
	dc.Clear()
	dc.SetRGBA(1, 1, 1, .6)
	dc.SetLineWidth(18)
	for x := -h; x < w+h; x += 70 {
		dc.DrawLine(float64(x), 0, float64(x+h), float64(h))
		dc.Stroke()
	}
	rect(dc, 0, 0, float64(w), 62, 0, "#60cc3e")
	img := dc.Image().(*image.RGBA)
	if len(r.backgrounds) < 4 {
		r.backgrounds[key] = cloneRGBA(img)
	}
	return gg.NewContextForImage(img)
}
func (r *Renderer) card(dc *gg.Context, p domain.Pull, raw []byte, x, y float64, w, h int) {
	// Draw each card on a small surface; rounded edges are already in its border.
	parent, offsetX, offsetY := dc, int(x)-8, int(y)-8
	dc = gg.NewContext(w+16, h+16)
	x, y = 8, 8
	if p.Stars >= 3 {
		draw.Draw(dc.Image().(*image.RGBA), image.Rect(int(x), int(y), int(x)+w, int(y)+h), r.gradient(w, h), image.Point{}, draw.Over)
	} else if p.Stars == 2 {
		rect(dc, x, y, float64(w), float64(h), 15, "#f2ba2e")
	} else {
		rect(dc, x, y, float64(w), float64(h), 15, "#c3cdda")
	}
	rect(dc, x+6, y+6, float64(w-12), float64(h-12), 10, "#ffffff")
	pw, ph := w-20, h-55
	if img, err := r.thumbnail(p.Name, raw, pw, ph); err == nil {
		draw.Draw(dc.Image().(*image.RGBA), image.Rect(int(x)+10, int(y)+10, int(x)+10+pw, int(y)+10+ph), img, image.Point{}, draw.Over)
	} else {
		rect(dc, x+10, y+10, float64(pw), float64(ph), 8, "#e6ecf4")
		initials := ""
		for _, word := range slices.Clip(bytes.Fields([]byte(p.Name))) {
			initials += domain.Clip(string(word), 1)
			if len([]rune(initials)) >= 2 {
				break
			}
		}
		r.text(dc, initials, 32, x+float64(w)/2, y+float64(ph)/2, "#5f6c7d")
	}
	r.label(dc, domain.Clip(p.Name, 45), 14, x+float64(w)/2, y+float64(h)-19, "#443834", float64(w-18))
	stars := max(0, min(p.Stars, 10))
	for i := 0; i < stars; i++ {
		cx := x + float64(w)/2 + float64(i)*24 - float64(stars-1)*12
		cy := y + float64(ph) + 8
		dc.SetHexColor("#ffe040")
		dc.NewSubPath()
		for j := 0; j < 10; j++ {
			angle := -math.Pi/2 + float64(j)*math.Pi/5
			rad := 11.0
			if j%2 == 1 {
				rad = 5
			}
			px, py := cx+rad*math.Cos(angle), cy+rad*math.Sin(angle)
			if j == 0 {
				dc.MoveTo(px, py)
			} else {
				dc.LineTo(px, py)
			}
		}
		dc.ClosePath()
		dc.Fill()
	}
	if p.New {
		rect(dc, x-4, y-6, 52, 22, 7, "#b81956")
		r.text(dc, "MỚI", 12, x+22, y+5, "#ffffff")
	} else if p.Shards > 0 {
		rect(dc, x-4, y-6, 86, 22, 7, "#533493")
		r.text(dc, fmt.Sprintf("+%d mảnh", p.Shards), 12, x+39, y+5, "#ffffff")
	}
	if p.Guaranteed {
		rect(dc, x+float64(w)-72, y-6, 76, 22, 7, "#174b3a")
		r.text(dc, "Bảo đảm", 12, x+float64(w)-34, y+5, "#ffffff")
	}
	img := dc.Image()
	draw.Draw(parent.Image().(*image.RGBA), image.Rect(offsetX, offsetY, offsetX+w+16, offsetY+h+16), img, image.Point{}, draw.Over)
}
func (r *Renderer) encode(img image.Image) ([]byte, error) {
	var b bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if rgba, ok := img.(*image.RGBA); ok {
		copy := *rgba
		img = &copy
		defer func() { copy.Pix = nil }()
		enc.BufferPool = r.pngBuffers
	}
	target := &encodingTarget{buffer: &b}
	err := enc.Encode(target, img)
	target.buffer = nil
	return b.Bytes(), err
}
func (r *Renderer) Gacha(ctx context.Context, pulls []domain.Pull, portraits map[string][]byte) ([]byte, error) {
	if len(pulls) != 1 && len(pulls) != 10 {
		return nil, errors.New("cần 1 hoặc 10 kết quả")
	}
	if err := r.acquire(ctx); err != nil {
		return nil, err
	}
	defer func() { <-r.slots }()
	w, h := 1020, 720
	if len(pulls) == 1 {
		w, h = 520, 420
	}
	dc := r.background(w, h)
	r.text(dc, "KẾT QUẢ SCOUT", 26, float64(w)/2, 30, "#153622")
	if len(pulls) == 1 {
		r.card(dc, pulls[0], portraits[pulls[0].Name], 135, 102, 250, 270)
	} else {
		offset := 0
		for row, n := range []int{3, 4, 3} {
			start := (1020 - (n*180 + (n-1)*36)) / 2
			for col := 0; col < n; col++ {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				p := pulls[offset]
				r.card(dc, p, portraits[p.Name], float64(start+col*216), float64(88+row*206), 180, 186)
				offset++
			}
		}
	}
	return r.encode(dc.Image())
}
func (r *Renderer) Collection(ctx context.Context, name string, p domain.Profile, poolSize int, portraits map[string][]byte) ([]byte, error) {
	if err := r.acquire(ctx); err != nil {
		return nil, err
	}
	defer func() { <-r.slots }()
	dc := r.background(940, 540)
	r.text(dc, "BỘ SƯU TẬP TRACEN", 24, 470, 30, "#153622")
	r.label(dc, domain.Clip(name, 40), 28, 470, 112, "#342e38", 860)
	r.text(dc, fmt.Sprintf("%d / %d UMA  |  %d CARATS  |  %d SCOUT  |  %d SSR", len(p.Owned), poolSize, p.Carats, p.Pulls, p.SSRCount), 17, 470, 170, "#4e5c6c")
	owned := p.Featured()
	for offset, name := range owned {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		r.card(dc, domain.Pull{Name: name, Stars: p.Stars(name)}, portraits[name], float64(34+offset*148), 300, 132, 180)
	}
	if len(owned) == 0 {
		r.text(dc, "Dùng /uma-gacha để nhận nhân vật đầu tiên.", 20, 470, 365, "#4e5c6c")
	}
	return r.encode(dc.Image())
}
func (r *Renderer) Guess(ctx context.Context, raw []byte, name string) (blur, clear []byte, err error) {
	if err = r.acquire(ctx); err != nil {
		return
	}
	defer func() { <-r.slots }()
	img, e := decode(raw)
	if e != nil {
		err = e
		return
	}
	portrait := fit(img, 380, 380)
	full := gg.NewContext(404, 450)
	full.SetHexColor("#f5faff")
	full.Clear()
	full.DrawImage(portrait, 12, 12)
	r.label(full, domain.Clip(name, 29), 20, 202, 420, "#2e3644", 380)
	clear, err = r.encode(full.Image())
	if err != nil {
		return
	}
	small := image.NewRGBA(image.Rect(0, 0, 20, 20))
	draw.ApproxBiLinear.Scale(small, small.Bounds(), portrait, portrait.Bounds(), draw.Src, nil)
	pixel := image.NewRGBA(image.Rect(0, 0, 380, 380))
	draw.NearestNeighbor.Scale(pixel, pixel.Bounds(), small, small.Bounds(), draw.Src, nil)
	full = gg.NewContext(404, 450)
	full.SetHexColor("#202634")
	full.Clear()
	full.DrawImage(pixel, 12, 12)
	r.text(full, "WHO IS THIS UMAMUSUME?", 18, 202, 420, "#ffe05c")
	blur, err = r.encode(full.Image())
	return
}

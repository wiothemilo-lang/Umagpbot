package render

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/gif"
	"image/png"
	"reflect"
	"strings"
	"testing"

	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
)

func portrait() []byte {
	img := image.NewRGBA(image.Rect(0, 0, 512, 768))
	for i := 0; i < len(img.Pix); i += 4 {
		copy(img.Pix[i:i+4], []byte{130, 180, 220, 255})
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}
func TestRenderDimensions(t *testing.T) {
	r, err := New(2)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	raw := portrait()
	images := map[string][]byte{"Gold Ship": raw}
	for _, n := range []int{1, 10} {
		pulls := make([]domain.Pull, n)
		for i := range pulls {
			pulls[i] = domain.Pull{Name: "Gold Ship", Stars: 1, New: true}
		}
		pulls[0].Stars = 3
		data, err := r.Gacha(ctx, pulls, images)
		if err != nil {
			t.Fatal(err)
		}
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		want := image.Pt(1020, 720)
		if n == 1 {
			want = image.Pt(520, 420)
		}
		if img.Bounds().Size() != want {
			t.Fatal(img.Bounds())
		}
	}
	p := domain.NewProfile()
	p.Owned = []string{"Gold Ship"}
	data, err := r.Collection(ctx, "Huấn luyện viên 日本語", p, 125, images)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil || img.Bounds().Size() != image.Pt(940, 540) {
		t.Fatal(err)
	}
	blur, clear, err := r.Guess(ctx, raw, "Gold Ship")
	if err != nil {
		t.Fatal(err)
	}
	for _, data := range [][]byte{blur, clear} {
		img, err = png.Decode(bytes.NewReader(data))
		if err != nil || img.Bounds().Size() != image.Pt(404, 450) {
			t.Fatal(err)
		}
	}
	if _, err = decode([]byte("invalid image")); err == nil {
		t.Fatal("bad image accepted")
	}
	if r.gradient(180, 186) != r.gradient(180, 186) {
		t.Fatal("gradient not cached")
	}
}
func TestCancelledRenderer(t *testing.T) {
	r, _ := New(1)
	r.slots <- struct{}{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := r.Gacha(ctx, []domain.Pull{{Name: "Uma", Stars: 1}}, nil); err == nil {
		t.Fatal("cancellation ignored")
	}
	<-r.slots
}

func TestShardBadgeAndFiveStarCollection(t *testing.T) {
	r, err := New(1)
	if err != nil {
		t.Fatal(err)
	}
	for _, ch := range "+10 mảnh MỚI Bảo đảm KẾT QUẢ SCOUT BỘ SƯU TẬP TRACEN Dùng /uma-gacha để nhận nhân vật đầu tiên.…" {
		if idx, err := r.font.GlyphIndex(nil, ch); err != nil || idx == 0 {
			t.Fatalf("missing badge glyph %q: %v", ch, err)
		}
	}
	ctx := context.Background()
	data, err := r.Gacha(ctx, []domain.Pull{{Name: "Runner", Stars: 3, Shards: 10, Guaranteed: true}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	red, green, blue, _ := img.At(140, 100).RGBA()
	if red>>8 != 0x53 || green>>8 != 0x34 || blue>>8 != 0x93 {
		t.Fatal("missing shard badge")
	}
	red, green, blue, _ = img.At(323, 100).RGBA()
	if red>>8 != 0x17 || green>>8 != 0x4b || blue>>8 != 0x3a {
		t.Fatal("missing guarantee badge")
	}
	p := domain.NewProfile()
	p.Owned = []string{domain.Pool1[0]}
	p.StarLevels[p.Owned[0]] = 5
	data, err = r.Collection(ctx, "Tester", p, 100, nil)
	if err != nil {
		t.Fatal(err)
	}
	img, err = png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	for i := range 5 {
		red, green, blue, _ = img.At(52+24*i, 433).RGBA()
		if red>>8 != 0xff || green>>8 != 0xe0 || blue>>8 != 0x40 {
			t.Fatalf("star %d missing from upgraded card", i+1)
		}
	}
}
func BenchmarkGacha10OneSSR(b *testing.B) {
	benchmarkGacha(b, false, true)
}
func BenchmarkGacha10OneSSRColdPortraits(b *testing.B) { benchmarkGacha(b, true, true) }
func BenchmarkGacha10OneSSRNoBufferReuse(b *testing.B) { benchmarkGacha(b, false, false) }
func benchmarkGacha(b *testing.B, cold, reuse bool) {
	r, _ := New(2)
	if !reuse {
		r.pngBuffers = nil
	}
	raw := portrait()
	images := map[string][]byte{}
	pulls := make([]domain.Pull, 10)
	for i := range pulls {
		name := fmt.Sprintf("Synthetic Uma %d", i)
		images[name] = raw
		pulls[i] = domain.Pull{Name: name, Stars: 1, New: true}
	}
	pulls[0].Stars = 3
	_, _ = r.Gacha(context.Background(), pulls, images)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if cold {
			r.mu.Lock()
			r.portraits = map[portraitKey]*image.RGBA{}
			r.portraitBytes = 0
			r.mu.Unlock()
		}
		if _, err := r.Gacha(context.Background(), pulls, images); err != nil {
			b.Fatal(err)
		}
	}
}

func TestPortraitCacheIsBoundedAndTracksContent(t *testing.T) {
	r, _ := New(2)
	raw := portrait()
	first, err := r.thumbnail("Uma", raw, 160, 131)
	if err != nil {
		t.Fatal(err)
	}
	second, err := r.thumbnail("Uma", raw, 160, 131)
	if err != nil || first != second {
		t.Fatal("portrait not cached", err)
	}
	for i := 0; i < 80; i++ {
		if _, err = r.thumbnail(fmt.Sprint("Uma", i), raw, 16, 16); err != nil {
			t.Fatal(err)
		}
	}
	if len(r.portraits) > 64 || r.portraitBytes > 16<<20 {
		t.Fatal("unbounded thumbnail cache")
	}
}
func TestEncoderBuffersBounded(t *testing.T) {
	r, err := New(2)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 100; i++ {
		buffer := r.pngBuffers.Get()
		r.pngBuffers.Put(buffer)
	}
	if len(r.pngBuffers) != 1 {
		t.Fatal("buffer was not reused")
	}
	for i := 0; i < 10; i++ {
		r.pngBuffers.Put(new(png.EncoderBuffer))
	}
	if len(r.pngBuffers) != 2 {
		t.Fatal("buffer pool exceeded worker budget")
	}
}

func TestBackgroundIsNotShared(t *testing.T) {
	r, _ := New(1)
	dc := r.background(120, 90)
	dc.SetHexColor("#000000")
	dc.DrawRectangle(10, 10, 50, 50)
	dc.Fill()
	// Drawing on a handed-out background must not pollute the cache:
	// a fresh background at the same size is the clean template again.
	fresh := r.background(120, 90)
	rr, gg, bb, _ := fresh.Image().At(20, 20).RGBA()
	if rr>>8 == 0 && gg>>8 == 0 && bb>>8 == 0 {
		t.Fatal("cached background canvas was mutated by caller")
	}
	// Two contexts from the same cache entry are independent canvases.
	a, b := r.background(120, 90), r.background(120, 90)
	a.SetHexColor("#000000")
	a.DrawRectangle(0, 0, 30, 30)
	a.Fill()
	br, bg, _ := func() (uint32, uint32, uint32) { r1, g1, b1, _ := b.Image().At(10, 10).RGBA(); return r1, g1, b1 }()
	if br>>8 == 0 && bg>>8 == 0 {
		t.Fatal("background contexts alias the same canvas")
	}
	_ = bb
}

func TestGachaOutputIndependentOfHistory(t *testing.T) {
	ctx := context.Background()
	raw := portrait()
	renderOnce := func(r *Renderer, name string, stars int, withImg bool) []byte {
		var imgs map[string][]byte
		if withImg {
			imgs = map[string][]byte{name: raw}
		}
		out, err := r.Gacha(ctx, []domain.Pull{{Name: name, Stars: stars}}, imgs)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	r1, _ := New(2)
	_ = renderOnce(r1, "Gold Ship", 3, true)
	second := renderOnce(r1, "Silver Lady", 1, false)
	r2, _ := New(2)
	fresh := renderOnce(r2, "Silver Lady", 1, false)
	if !bytes.Equal(second, fresh) {
		t.Fatal("Gacha output depends on renderer history")
	}
}

func TestGuessWideNameStaysInFrame(t *testing.T) {
	r, _ := New(1)
	// 29 fullwidth runes at size 20 far exceed the 380px label budget.
	name := strings.Repeat("Ｗ", 29)
	_, clear, err := r.Guess(context.Background(), portrait(), name)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(clear))
	if err != nil {
		t.Fatal(err)
	}
	// Label row is y~400-445; ink (dark #2e3644) must not touch the side
	// margins, which would mean the text ran off the canvas.
	inkAtEdge := false
	for y := 400; y < 450 && !inkAtEdge; y++ {
		for x := 0; x < 404; x++ {
			rr, gg, _, _ := img.At(x, y).RGBA()
			if x < 8 || x > 395 {
				if rr>>8 < 100 && gg>>8 < 120 {
					inkAtEdge = true
					break
				}
			}
		}
	}
	if inkAtEdge {
		t.Fatal("guess name label overflowed the canvas width")
	}
}

func TestDecodeGIFAndEmpty(t *testing.T) {
	var buf bytes.Buffer
	g := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for i := 0; i < len(g.Pix); i += 4 {
		copy(g.Pix[i:i+4], []byte{200, 30, 30, 255})
	}
	if err := gif.Encode(&buf, g, nil); err != nil {
		t.Fatal(err)
	}
	img, err := decode(buf.Bytes())
	if err != nil {
		t.Fatalf("GIF portrait rejected: %v", err)
	}
	if img.Bounds().Dx() != 4 {
		t.Fatal("GIF size:", img.Bounds())
	}
	if _, err := decode(nil); err == nil {
		t.Fatal("empty image accepted")
	}
	if _, err := decode([]byte{}); err == nil {
		t.Fatal("empty image accepted")
	}
}

func TestPNGBufferReusePreservesOutput(t *testing.T) {
	r, _ := New(2)
	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	pooled, err := r.encode(img)
	if err != nil {
		t.Fatal(err)
	}
	r.pngBuffers = nil
	unpooled, err := r.encode(img)
	if err != nil || !bytes.Equal(pooled, unpooled) {
		t.Fatal("PNG changed with buffer reuse", err)
	}
}

func TestEncoderBufferDoesNotRetainCanvasOrOutput(t *testing.T) {
	r, _ := New(1)
	if _, err := r.encode(image.NewRGBA(image.Rect(0, 0, 1020, 720))); err != nil {
		t.Fatal(err)
	}
	buffer := r.pngBuffers.Get()
	defer r.pngBuffers.Put(buffer)
	// Inspect the retained references in the standard library buffer without
	// unsafe access. This catches accidental retention when changing encode.
	value := reflect.ValueOf(buffer).Elem()
	canvas := value.FieldByName("m").Elem().Elem().FieldByName("Pix")
	output := value.FieldByName("w").Elem().Elem().FieldByName("buffer")
	if !canvas.IsNil() || !output.IsNil() {
		t.Fatal("PNG pool retains full image/output backing storage")
	}
}

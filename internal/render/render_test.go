package render

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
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
func BenchmarkGacha10OneSSR(b *testing.B) {
	benchmarkGacha(b, false)
}
func BenchmarkGacha10OneSSRColdPortraits(b *testing.B) { benchmarkGacha(b, true) }
func benchmarkGacha(b *testing.B, cold bool) {
	r, _ := New(2)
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

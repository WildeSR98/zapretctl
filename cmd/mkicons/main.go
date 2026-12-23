// mkicons рисует значки трея по состоянию zapret: значок программы с цветным
// кружком в правом нижнем углу. Источник — cmd/zapretctl/winres/icon.png,
// результат — cmd/zapretctl/gui_assets/icon-<состояние>.ico.
//
//	go run ./cmd/mkicons
package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
)

const (
	src    = "cmd/zapretctl/winres/icon.png"
	outDir = "cmd/zapretctl/gui_assets"
	size   = 32
	// Кружок-индикатор: центр и радиус в пикселях значка.
	center, radius = 24.5, 6.0
)

var states = []struct {
	name  string
	color color.NRGBA
}{
	{"service", color.NRGBA{0x2e, 0xcc, 0x71, 0xff}}, // служба zapret работает
	{"manual", color.NRGBA{0xf1, 0xc4, 0x0f, 0xff}},  // движок запущен вручную
	{"stopped", color.NRGBA{0xe7, 0x4c, 0x3c, 0xff}}, // служба установлена, но не работает
	{"off", color.NRGBA{0x95, 0xa5, 0xa6, 0xff}},     // zapret не запущен
}

var edge = color.NRGBA{0x14, 0x1a, 0x22, 0xff}

func main() {
	data, err := os.ReadFile(src)
	if err != nil {
		fail(err)
	}
	base, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		fail(err)
	}
	if base.Bounds() != image.Rect(0, 0, size, size) {
		fail(fmt.Errorf("%s: ожидался значок %d×%d", src, size, size))
	}
	for _, st := range states {
		path := filepath.Join(outDir, "icon-"+st.name+".ico")
		if err := os.WriteFile(path, ico(withBadge(base, st.color)), 0o644); err != nil {
			fail(err)
		}
		fmt.Println(path)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}

// withBadge рисует кружок с каймой поверх значка и возвращает пиксели BGRA
// (premultiplied, сверху вниз). Цвет пикселя — доля накрытых им подточек
// (8×8), так края кружка получаются сглаженными.
func withBadge(base image.Image, fill color.NRGBA) []byte {
	const steps = 8
	px := make([]byte, size*size*4)
	total := float64(steps * steps)
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			r, g, b, a := base.At(x, y).RGBA() // premultiplied, 0..0xffff
			var cr, cg, cb, covered float64
			for sy := 0; sy < steps; sy++ {
				for sx := 0; sx < steps; sx++ {
					d := math.Hypot(float64(x)+(float64(sx)+0.5)/steps-center, float64(y)+(float64(sy)+0.5)/steps-center)
					var c color.NRGBA
					switch {
					case d <= radius-0.5:
						c = fill
					case d <= radius+0.5:
						c = edge
					default:
						continue
					}
					cr, cg, cb, covered = cr+float64(c.R), cg+float64(c.G), cb+float64(c.B), covered+1
				}
			}
			keep := 1 - covered/total
			i := (y*size + x) * 4
			px[i+0] = uint8(float64(b>>8)*keep + cb/total)
			px[i+1] = uint8(float64(g>>8)*keep + cg/total)
			px[i+2] = uint8(float64(r>>8)*keep + cr/total)
			px[i+3] = uint8(float64(a>>8)*keep + 255*covered/total)
		}
	}
	return px
}

// ico собирает файл .ico с одним 32-битным образом: ICONDIR с записью
// (образ начинается сразу за ними, с BITMAPINFOHEADER), затем заголовок
// (высота удвоена — пиксели и маска), пиксели и пустая маска прозрачности.
func ico(pixels []byte) []byte {
	const (
		headerLen   = 40              // BITMAPINFOHEADER
		imageOffset = 6 + 16          // ICONDIR + ICONDIRENTRY
		maskLen     = size / 8 * size // строка маски выровнена до 32 бит
	)
	imageLen := headerLen + len(pixels) + maskLen
	buf := make([]byte, imageOffset+imageLen)
	binary.LittleEndian.PutUint16(buf[2:], 1)   // тип: значок
	binary.LittleEndian.PutUint16(buf[4:], 1)   // один образ
	buf[6], buf[7] = size, size                 // ширина и высота
	binary.LittleEndian.PutUint16(buf[10:], 1)  // плоскости
	binary.LittleEndian.PutUint16(buf[12:], 32) // глубина цвета
	binary.LittleEndian.PutUint32(buf[14:], uint32(imageLen))
	binary.LittleEndian.PutUint32(buf[18:], imageOffset)
	h := buf[imageOffset:]
	binary.LittleEndian.PutUint32(h[0:], headerLen)
	binary.LittleEndian.PutUint32(h[4:], size)
	binary.LittleEndian.PutUint32(h[8:], size*2)
	binary.LittleEndian.PutUint16(h[12:], 1)
	binary.LittleEndian.PutUint16(h[14:], 32)
	binary.LittleEndian.PutUint32(h[20:], uint32(len(pixels)+maskLen))
	copy(buf[imageOffset+headerLen:], pixels)
	return buf
}

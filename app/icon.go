//go:build windows

package main

import (
	"bytes"
	"encoding/binary"
	"strconv"
)

const icoSize = 32

type rgba struct{ r, g, b, a uint8 }

var font3x5 = map[rune][5]uint8{
	'0': {7, 5, 5, 5, 7},
	'1': {2, 6, 2, 2, 7},
	'2': {7, 1, 7, 4, 7},
	'3': {7, 1, 7, 1, 7},
	'4': {5, 5, 7, 1, 1},
	'5': {7, 4, 7, 1, 7},
	'6': {7, 4, 7, 5, 7},
	'7': {7, 1, 1, 1, 1},
	'8': {7, 5, 7, 5, 7},
	'9': {7, 5, 7, 1, 7},
}

func levelColor(p int) rgba {
	switch {
	case p > 50:
		return rgba{64, 200, 96, 255}
	case p > 20:
		return rgba{250, 175, 20, 255}
	default:
		return rgba{235, 60, 55, 255}
	}
}

type canvas [icoSize * icoSize]rgba

func (c *canvas) set(x, y int, col rgba) {
	if x >= 0 && y >= 0 && x < icoSize && y < icoSize {
		c[y*icoSize+x] = col
	}
}

func (c *canvas) rect(x0, y0, x1, y1 int, col rgba) {
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			c.set(x, y, col)
		}
	}
}

// outline adds a 1px dark halo around opaque pixels so shapes read on any background.
func (c *canvas) outline() {
	var src canvas = *c
	halo := rgba{0, 0, 0, 200}
	for y := 0; y < icoSize; y++ {
		for x := 0; x < icoSize; x++ {
			if src[y*icoSize+x].a != 0 {
				continue
			}
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					nx, ny := x+dx, y+dy
					if nx >= 0 && ny >= 0 && nx < icoSize && ny < icoSize && src[ny*icoSize+nx].a != 0 {
						c[y*icoSize+x] = halo
						dx, dy = 2, 2
					}
				}
			}
		}
	}
}

// buildIcon renders the lowest battery percent as digits with a fill bar beneath.
// A negative percent renders a grey empty battery outline (no devices).
func buildIcon(percent int) []byte {
	var c canvas
	if percent < 0 {
		grey := rgba{150, 150, 150, 255}
		c.rect(3, 8, 27, 24, grey)
		c.rect(5, 10, 25, 22, rgba{})
		c.rect(27, 12, 30, 20, grey)
		c.outline()
		return encodeICO(&c)
	}
	if percent > 100 {
		percent = 100
	}
	col := levelColor(percent)

	// Digits.
	s := strconv.Itoa(percent)
	scale := 4
	if len(s) > 2 {
		scale = 2
	}
	w := (len(s)*4 - 1) * scale
	x0 := (icoSize - w) / 2
	y0 := 3
	if scale == 2 {
		y0 = 8
	}
	for i, ch := range s {
		g := font3x5[ch]
		for row := 0; row < 5; row++ {
			for colb := 0; colb < 3; colb++ {
				if g[row]&(1<<uint(2-colb)) != 0 {
					c.rect(x0+(i*4+colb)*scale, y0+row*scale, x0+(i*4+colb+1)*scale, y0+(row+1)*scale, col)
				}
			}
		}
	}

	// Bar: outline plus proportional fill.
	frame := rgba{235, 235, 235, 255}
	c.rect(2, 25, 30, 31, frame)
	c.rect(3, 26, 29, 30, rgba{})
	fill := 26 * percent / 100
	if percent > 0 && fill == 0 {
		fill = 1
	}
	c.rect(3, 26, 3+fill, 30, col)
	c.outline()
	return encodeICO(&c)
}

// encodeICO wraps the canvas as a 32-bit BMP-in-ICO image.
func encodeICO(c *canvas) []byte {
	var b bytes.Buffer
	le := binary.LittleEndian
	andRow := ((icoSize + 31) / 32) * 4
	imgSize := 40 + icoSize*icoSize*4 + andRow*icoSize

	binary.Write(&b, le, [3]uint16{0, 1, 1})
	b.Write([]byte{icoSize, icoSize, 0, 0})
	binary.Write(&b, le, uint16(1))
	binary.Write(&b, le, uint16(32))
	binary.Write(&b, le, uint32(imgSize))
	binary.Write(&b, le, uint32(22))

	binary.Write(&b, le, uint32(40))
	binary.Write(&b, le, int32(icoSize))
	binary.Write(&b, le, int32(icoSize*2))
	binary.Write(&b, le, uint16(1))
	binary.Write(&b, le, uint16(32))
	binary.Write(&b, le, [6]uint32{0, uint32(icoSize * icoSize * 4), 0, 0, 0, 0})

	for y := icoSize - 1; y >= 0; y-- {
		for x := 0; x < icoSize; x++ {
			p := c[y*icoSize+x]
			b.Write([]byte{p.b, p.g, p.r, p.a})
		}
	}
	b.Write(make([]byte, andRow*icoSize))
	return b.Bytes()
}

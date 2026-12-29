package clip

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math/bits"
)

// Windows programs exchange images as a DIB: a BITMAPINFOHEADER, possibly
// colour masks, then rows of pixels, normally from the bottom up.

const (
	dibHeader    = 40
	biRGB        = 0
	biBitfields  = 3
	maxPixels    = 100 << 20
	pngSignature = "\x89PNG\r\n\x1a\n"
)

var errImage = errors.New("unsupported or damaged image")

// TrimPNG removes anything after the end of a PNG. Windows rounds clipboard
// memory up, so what is read back can be longer than what was written.
func TrimPNG(b []byte) ([]byte, error) {
	if !bytes.HasPrefix(b, []byte(pngSignature)) {
		return nil, errImage
	}
	for at := len(pngSignature); at+12 <= len(b); {
		end := uint64(at) + 12 + uint64(binary.BigEndian.Uint32(b[at:]))
		if end > uint64(len(b)) {
			break
		}
		if string(b[at+4:at+8]) == "IEND" {
			return b[:end], nil
		}
		at = int(end)
	}
	return nil, errImage
}

// PNGToDIB makes a 24-bit DIB. Programs disagree about transparency in DIBs, so
// transparent areas become white; those that understand PNG get the original.
func PNGToDIB(b []byte) ([]byte, error) {
	cfg, err := png.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > maxPixels/cfg.Height {
		return nil, errImage
	}
	src, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	w, h := cfg.Width, cfg.Height
	flat := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(flat, flat.Rect, image.White, image.Point{}, draw.Src)
	draw.Draw(flat, flat.Rect, src, src.Bounds().Min, draw.Over)

	stride := (w*3 + 3) &^ 3
	out := make([]byte, dibHeader+stride*h)
	le := binary.LittleEndian
	le.PutUint32(out[0:], dibHeader)
	le.PutUint32(out[4:], uint32(w))
	le.PutUint32(out[8:], uint32(h))
	le.PutUint16(out[12:], 1)
	le.PutUint16(out[14:], 24)
	le.PutUint32(out[20:], uint32(stride*h))
	for y := range h {
		row := out[dibHeader+stride*(h-1-y):]
		px := flat.Pix[y*flat.Stride:]
		for x := range w {
			row[x*3], row[x*3+1], row[x*3+2] = px[x*4+2], px[x*4+1], px[x*4]
		}
	}
	return out, nil
}

// DIBToPNG reads the 24 and 32-bit DIBs that current programs produce.
func DIBToPNG(b []byte) ([]byte, error) {
	if len(b) < dibHeader {
		return nil, errImage
	}
	le := binary.LittleEndian
	head := int64(le.Uint32(b))
	w, h := int64(int32(le.Uint32(b[4:]))), int64(int32(le.Uint32(b[8:])))
	depth, compression := le.Uint16(b[14:]), le.Uint32(b[16:])
	colours := int64(le.Uint32(b[32:]))
	topDown := h < 0
	if topDown {
		h = -h
	}
	if head < dibHeader || head > 1024 || w < 1 || h < 1 || w > maxPixels/h || colours > 256 ||
		(depth != 24 && depth != 32) {
		return nil, errImage
	}

	masks := [4]uint32{0xFF0000, 0xFF00, 0xFF, 0xFF000000}
	data := head + colours*4
	switch {
	case compression == biRGB:
	case compression == biBitfields && depth == 32 && int64(len(b)) >= dibHeader+12:
		// Straight after the first 40 bytes, inside or following the header.
		for i := range 3 {
			masks[i] = le.Uint32(b[dibHeader+4*i:])
		}
		if head == dibHeader {
			data += 12
		}
		if head >= dibHeader+16 && int64(len(b)) >= dibHeader+16 {
			masks[3] = le.Uint32(b[dibHeader+12:])
		}
	default:
		return nil, errImage
	}
	stride := (w*int64(depth)/8 + 3) &^ 3
	if int64(len(b)) < data+stride*h {
		return nil, errImage
	}

	img := image.NewNRGBA(image.Rect(0, 0, int(w), int(h)))
	transparent := true
	for y := range int(h) {
		from := int64(y)
		if !topDown {
			from = h - 1 - from
		}
		row := b[data+from*stride:]
		for x := range int(w) {
			c := color.NRGBA{A: 255}
			if depth == 24 {
				c.B, c.G, c.R = row[x*3], row[x*3+1], row[x*3+2]
			} else {
				v := le.Uint32(row[x*4:])
				c = color.NRGBA{channel(v, masks[0]), channel(v, masks[1]), channel(v, masks[2]), channel(v, masks[3])}
			}
			transparent = transparent && c.A == 0
			img.SetNRGBA(x, y, c)
		}
	}
	if transparent { // the spare byte was left at zero, not meant as invisible
		for i := 3; i < len(img.Pix); i += 4 {
			img.Pix[i] = 255
		}
	}
	var out bytes.Buffer
	err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&out, img)
	return out.Bytes(), err
}

func channel(v, mask uint32) uint8 {
	if mask == 0 {
		return 0
	}
	shift := bits.TrailingZeros32(mask)
	return uint8(uint64((v&mask)>>shift) * 255 / uint64(mask>>shift))
}

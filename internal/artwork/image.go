package artwork

import (
	"bytes"
	"context"
	"image"
	"image/jpeg"
	_ "image/png"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"utsuri/internal/domain"
)

func (c *Client) Picture(ctx context.Context, path string, still bool) (file, veiled []byte, err error) {
	address := PictureURL(path)
	if address == "" {
		return nil, nil, domain.E(domain.CodeInvalidArgument, "picture", nil)
	}
	data, err := c.get(ctx, address, 16<<20, false)
	if err != nil {
		return nil, nil, err
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 40000000/cfg.Height || format != "jpeg" && format != "png" && format != "webp" {
		return nil, nil, failure(err)
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil || src.Bounds().Dx() != cfg.Width || src.Bounds().Dy() != cfg.Height {
		return nil, nil, failure(err)
	}
	if !still {
		return data, nil, nil
	}
	if cfg.Height > cfg.Width*4 {
		return nil, nil, failure(nil)
	}
	full := scale(src, 584)
	small := scale(full, 292)
	for range 3 {
		small = blur(blur(small))
	}
	file, err = encode(full)
	if err == nil {
		veiled, err = encode(small)
	}
	return
}

func scale(src image.Image, width int) *image.RGBA {
	b := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, width, max(1, (b.Dy()*width+b.Dx()/2)/b.Dx())))
	draw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, b, draw.Src, nil)
	return dst
}

// Transpose each pass so the next one blurs the other axis.
func blur(src *image.RGBA) *image.RGBA {
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	dst := image.NewRGBA(image.Rect(0, 0, h, w))
	const radius = 24
	for y := range h {
		var sum [3]int
		for x := -radius; x < w; x++ {
			right := min(w-1, x+radius)
			left := max(0, x-radius)
			for c := range sum {
				if x+radius < w {
					sum[c] += int(src.Pix[y*src.Stride+4*right+c])
				}
				if x > radius {
					sum[c] -= int(src.Pix[y*src.Stride+4*(left-1)+c])
				}
				if x >= 0 {
					dst.Pix[x*dst.Stride+y*4+c] = uint8(sum[c] / (right - left + 1))
				}
			}
			if x >= 0 {
				dst.Pix[x*dst.Stride+y*4+3] = 255
			}
		}
	}
	return dst
}

func encode(src image.Image) ([]byte, error) {
	var b bytes.Buffer
	if err := jpeg.Encode(&b, src, &jpeg.Options{Quality: 85}); err != nil {
		return nil, failure(err)
	}
	return b.Bytes(), nil
}

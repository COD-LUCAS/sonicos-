package media

import (
	"bytes"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"

	_ "golang.org/x/image/webp"
)

const (
	pdfPageMaxWidthPt  = 595.0 // A4 width in points (72 dpi)
	pdfPageMaxHeightPt = 842.0 // A4 height in points
)

// ImagesToPDF converts one or more decoded image byte slices (JPEG, PNG, GIF,
// or WebP) into a standards-compliant multi-page PDF document in pure Go.
func ImagesToPDF(images [][]byte) ([]byte, error) {
	if len(images) == 0 {
		return nil, fmt.Errorf("at least one image is required")
	}

	type pdfPageAsset struct {
		jpegBytes []byte
		pxW       int
		pxH       int
		ptW       float64
		ptH       float64
	}

	assets := make([]pdfPageAsset, 0, len(images))
	for i, raw := range images {
		if len(raw) == 0 {
			return nil, fmt.Errorf("image %d is empty", i+1)
		}
		img, _, err := image.Decode(bytes.NewReader(raw))
		if err != nil {
			return nil, fmt.Errorf("decode image %d: %w", i+1, err)
		}
		bounds := img.Bounds()
		w, h := bounds.Dx(), bounds.Dy()
		if w <= 0 || h <= 0 {
			return nil, fmt.Errorf("image %d has invalid dimensions %dx%d", i+1, w, h)
		}

		var jpgBuf bytes.Buffer
		if err := jpeg.Encode(&jpgBuf, img, &jpeg.Options{Quality: 90}); err != nil {
			return nil, fmt.Errorf("encode image %d as JPEG: %w", i+1, err)
		}

		ptW := float64(w)
		ptH := float64(h)
		scale := 1.0
		if ptW > pdfPageMaxWidthPt {
			if s := pdfPageMaxWidthPt / ptW; s < scale {
				scale = s
			}
		}
		if ptH*scale > pdfPageMaxHeightPt {
			if s := pdfPageMaxHeightPt / ptH; s < scale {
				scale = s
			}
		}
		ptW *= scale
		ptH *= scale

		assets = append(assets, pdfPageAsset{
			jpegBytes: jpgBuf.Bytes(),
			pxW:       w,
			pxH:       h,
			ptW:       ptW,
			ptH:       ptH,
		})
	}

	// Object IDs:
	// 1 = Catalog
	// 2 = Pages
	// For each page i (0..N-1):
	//   pageID    = 3 + i*3
	//   contentID = 3 + i*3 + 1
	//   imageID   = 3 + i*3 + 2
	n := len(assets)
	totalObjs := 2 + n*3
	offsets := make([]int, totalObjs+1)

	var out bytes.Buffer
	out.WriteString("%PDF-1.4\n%\xff\xff\xff\xff\n")

	writeObjHeader := func(id int) {
		offsets[id] = out.Len()
		fmt.Fprintf(&out, "%d 0 obj\n", id)
	}

	// 1: Catalog
	writeObjHeader(1)
	out.WriteString("<< /Type /Catalog /Pages 2 0 R >>\nendobj\n")

	// 2: Pages
	writeObjHeader(2)
	out.WriteString("<< /Type /Pages /Kids [")
	for i := 0; i < n; i++ {
		if i > 0 {
			out.WriteByte(' ')
		}
		fmt.Fprintf(&out, "%d 0 R", 3+i*3)
	}
	fmt.Fprintf(&out, "] /Count %d >>\nendobj\n", n)

	for i, a := range assets {
		pageID := 3 + i*3
		contentID := pageID + 1
		imageID := pageID + 2

		// Page object
		writeObjHeader(pageID)
		fmt.Fprintf(
			&out,
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %.2f %.2f] /Resources << /XObject << /Im0 %d 0 R >> >> /Contents %d 0 R >>\nendobj\n",
			a.ptW, a.ptH, imageID, contentID,
		)

		// Content stream placing /Im0 edge-to-edge on the page
		stream := fmt.Sprintf("q\n%.2f 0 0 %.2f 0 0 cm\n/Im0 Do\nQ\n", a.ptW, a.ptH)
		writeObjHeader(contentID)
		fmt.Fprintf(&out, "<< /Length %d >>\nstream\n%sendstream\nendobj\n", len(stream), stream)

		// Image XObject
		writeObjHeader(imageID)
		fmt.Fprintf(
			&out,
			"<< /Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /DCTDecode /Length %d >>\nstream\n",
			a.pxW, a.pxH, len(a.jpegBytes),
		)
		out.Write(a.jpegBytes)
		out.WriteString("\nendstream\nendobj\n")
	}

	xrefOffset := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n", totalObjs+1)
	out.WriteString("0000000000 65535 f \n")
	for id := 1; id <= totalObjs; id++ {
		fmt.Fprintf(&out, "%010d 00000 n \n", offsets[id])
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", totalObjs+1, xrefOffset)

	return out.Bytes(), nil
}

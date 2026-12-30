package server

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/xml"
	"image"
	"io"
	"path"
	"slices"
	"strings"

	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
	"github.com/richardlehane/mscfb"
	_ "golang.org/x/image/webp"
)

const intakeUnpackedLimit = 64 << 20

func intakeMIME(name string) string {
	if typ := officeShareType(name); typ != "" {
		return typ
	}
	return map[string]string{".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".png": "image/png", ".webp": "image/webp", ".mov": "video/quicktime", ".mp4": "video/mp4", ".pdf": "application/pdf"}[strings.ToLower(path.Ext(name))]
}

// Only local delegated roots can create a private intake. ReadAt makes
// document structures seekable without loading the complete file.
func validateIntake(ctx context.Context, root *files.Root, u store.Upload) (string, string, string) {
	f, info, err := root.OpenRegular(u.TempPath)
	if err != nil {
		return "", "", "upload_result_uncertain"
	}
	defer f.Close()
	if info.Identity != u.Identity || info.Size != u.ExpectedSize || info.Size > u.Policy.Max {
		return "", "", "size_mismatch"
	}
	ra, ok := f.(io.ReaderAt)
	if !ok {
		return "", "", "capability_unavailable"
	}
	typ := intakeMIME(u.Path)
	if typ == "" || !slices.Contains(u.Policy.Allowed, typ) {
		return "", "", "mime_not_allowed"
	}
	head := make([]byte, min(info.Size, 512))
	if _, err = ra.ReadAt(head, 0); err != nil {
		return "", "", "upload_result_uncertain"
	}
	code := ""
	switch strings.ToLower(path.Ext(u.Path)) {
	case ".jpg", ".jpeg", ".png", ".webp":
		cfg, format, e := image.DecodeConfig(io.LimitReader(f, 2<<20))
		if e != nil || "image/"+format != typ {
			code = "extension_mismatch"
			break
		}
		if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 64000000/cfg.Height {
			code = "too_large"
			break
		}
		tail := make([]byte, min(info.Size, 12))
		_, e = ra.ReadAt(tail, info.Size-int64(len(tail)))
		if e != nil || format == "jpeg" && !bytes.HasSuffix(tail, []byte{255, 217}) || format == "png" && !bytes.HasSuffix(tail, []byte{73, 69, 78, 68, 174, 66, 96, 130}) || format == "webp" && (len(head) < 12 || int64(binary.LittleEndian.Uint32(head[4:8]))+8 != info.Size) {
			code = "invalid_document_structure"
		}
	case ".mov", ".mp4":
		if len(head) < 16 || string(head[4:8]) != "ftyp" || (string(head[8:12]) == "qt  ") != (typ == "video/quicktime") {
			code = "extension_mismatch"
			break
		}
		mp := movieProbe{ctx: ctx, src: f, remaining: 8192}
		mp.boxes(0, info.Size, "")
		if !mp.videoHandler || !mp.mdat || mp.remaining <= 0 {
			code = "invalid_document_structure"
		}
	case ".pdf":
		tail := make([]byte, min(info.Size, 4096))
		_, e := ra.ReadAt(tail, info.Size-int64(len(tail)))
		if !bytes.HasPrefix(head, []byte("%PDF-")) {
			code = "extension_mismatch"
		} else if e != nil || !bytes.Contains(tail, []byte("startxref")) || !bytes.HasSuffix(bytes.TrimSpace(tail), []byte("%%EOF")) {
			code = "invalid_document_structure"
		}
	case ".doc", ".ppt", ".xls":
		if info.Size > 50<<20 {
			code = "too_large"
			break
		}
		if !bytes.HasPrefix(head, []byte{208, 207, 17, 224, 161, 177, 26, 225}) {
			code = "extension_mismatch"
			break
		}
		if !oleMain(ra, typ) {
			code = "invalid_document_structure"
		}
	case ".docx", ".pptx", ".xlsx":
		if !bytes.HasPrefix(head, []byte("PK\x03\x04")) {
			code = "extension_mismatch"
			break
		}
		code = validateOfficeArchive(ctx, ra, info.Size, u.Path, u.Policy.Unpacked)
	default:
		code = "mime_not_allowed"
	}
	if ctx.Err() != nil || files.Changed(info, f) != nil {
		return "", "", "upload_result_uncertain"
	}
	return typ, info.Version, code
}

func oleMain(r io.ReaderAt, typ string) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	doc, err := mscfb.New(r)
	if err != nil {
		return false
	}
	for i := 0; i < 8192; i++ {
		f, e := doc.Next()
		if e == io.EOF {
			return ok
		}
		if e != nil {
			return false
		}
		if f.Name == "EncryptedPackage" || f.Name == "EncryptionInfo" {
			return false
		}
		if len(f.Path) != 0 || f.Size < 8 {
			continue
		}
		if typ == "application/msword" && f.Name == "WordDocument" || typ == "application/vnd.ms-excel" && (f.Name == "Workbook" || f.Name == "Book") || typ == "application/vnd.ms-powerpoint" && f.Name == "PowerPoint Document" {
			var prefix [8]byte
			if _, err := io.ReadFull(f, prefix[:]); err != nil {
				return false
			}
			ok = true
		}
	}
	return false
}

func validateOfficeArchive(ctx context.Context, src io.ReaderAt, size int64, name string, limit int64) string {
	const bad = "invalid_document_structure"
	const large = "expanded_size_exceeded"
	if size > 64<<20 {
		return large
	}
	z, e := zip.NewReader(src, size)
	if e != nil || len(z.File) > 8192 {
		return bad
	}
	main := map[string][3]string{
		".docx": {"word/document.xml", "document", "wordprocessingml.document"},
		".xlsx": {"xl/workbook.xml", "workbook", "spreadsheetml.sheet"},
		".pptx": {"ppt/presentation.xml", "presentation", "presentationml.presentation"},
	}[strings.ToLower(path.Ext(name))]
	seen := map[string]bool{}
	left := limit
	for _, entry := range z.File {
		n := strings.TrimSuffix(entry.Name, "/")
		if n == "" || seen[n] || n == ".." || strings.HasPrefix(n, "../") || strings.Contains(n, "\\") || strings.HasPrefix(n, "/") || path.Clean(n) != n || entry.Flags&1 != 0 {
			return bad
		}
		seen[n] = true
		if entry.UncompressedSize64 > uint64(left) {
			return large
		}
		left -= int64(entry.UncompressedSize64)
	}
	types, rel, body := false, false, false
	left = limit
	for _, entry := range z.File {
		if ctx.Err() != nil {
			return bad
		}
		f, e := entry.Open()
		if e != nil {
			return bad
		}
		r := &io.LimitedReader{R: f, N: left + 1}
		if entry.Name == main[0] || entry.Name == "_rels/.rels" || entry.Name == "[Content_Types].xml" {
			decoder := xml.NewDecoder(r)
			depth, roots := 0, 0
			for {
				token, err := decoder.Token()
				if err == io.EOF {
					break
				}
				if err != nil {
					f.Close()
					if r.N == 0 {
						return large
					}
					return bad
				}
				switch el := token.(type) {
				case xml.StartElement:
					depth++
					if depth > 128 {
						f.Close()
						return bad
					}
					if depth == 1 {
						roots++
						if entry.Name == main[0] && el.Name.Local == main[1] {
							body = true
						}
					}
					if depth != 2 || entry.Name == main[0] {
						continue
					}
					attrs := map[string]string{}
					for _, attr := range el.Attr {
						attrs[attr.Name.Local] = attr.Value
					}
					if entry.Name == "_rels/.rels" && el.Name.Local == "Relationship" && strings.HasSuffix(attrs["Type"], "/officeDocument") && attrs["TargetMode"] != "External" && strings.TrimPrefix(attrs["Target"], "/") == main[0] {
						rel = true
					}
					if entry.Name == "[Content_Types].xml" && el.Name.Local == "Override" && attrs["PartName"] == "/"+main[0] && attrs["ContentType"] == "application/vnd.openxmlformats-officedocument."+main[2]+".main+xml" {
						types = true
					}
				case xml.EndElement:
					depth--
				}
			}
			if roots != 1 || depth != 0 {
				f.Close()
				return bad
			}
		}
		_, err := io.Copy(io.Discard, r)
		f.Close()
		if r.N == 0 {
			return large
		}
		if err != nil {
			return bad
		}
		left = r.N - 1
	}
	if !types || !rel || !body {
		return bad
	}
	return ""
}

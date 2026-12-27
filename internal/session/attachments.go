package session

import (
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
)

const maxAttachmentBytes = 5 << 20

var attachmentExtByMIME = map[string]string{
	"image/png":  "png",
	"image/jpeg": "jpg",
	"image/gif":  "gif",
	"image/webp": "webp",
}

var attachmentMIMEByExt = func() map[string]string {
	m := make(map[string]string, len(attachmentExtByMIME))
	for mime, ext := range attachmentExtByMIME {
		m[ext] = mime
	}
	m["jpeg"] = "image/jpeg"
	return m
}()

// The strict pattern doubles as path-traversal protection (no "..", no "/"
// can pass).
var attachmentFilenameRE = regexp.MustCompile(
	`^([0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12})\.(png|jpe?g|gif|webp)$`,
)

// Anything that isn't a bare relative path under attachments/ is left alone
// so external images and historical absolute URLs survive the rewriters
// intact.
var attachmentMarkdownRE = regexp.MustCompile(
	`!\[([^\]]*)\]\(attachments/([A-Za-z0-9._-]+)(?:\s+"[^"]*")?\)`,
)

// crypto/rand is the only randomness source — no fallback to time-based IDs
// even on rand failure (which only happens if the kernel can't seed, in which
// case we want to refuse to write anything).
func randomUUID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("read random bytes for uuid: %w", err)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

// Each successful call writes a new file even for byte-identical pastes:
// UUIDs over content-addressing, to avoid worrying about hash collisions and
// to keep the original-name alt text decoupled from on-disk identity.
func saveAttachment(reviewPath string, data []byte) (string, error) {
	if len(data) == 0 {
		return "", errors.New("empty attachment payload")
	}
	if len(data) > maxAttachmentBytes {
		return "", fmt.Errorf("attachment too large: %d bytes (max %d)", len(data), maxAttachmentBytes)
	}

	mime := http.DetectContentType(data)
	// DetectContentType may return "image/jpeg; charset=utf-8" — strip params.
	if idx := strings.Index(mime, ";"); idx >= 0 {
		mime = strings.TrimSpace(mime[:idx])
	}
	ext, ok := attachmentExtByMIME[mime]
	if !ok {
		return "", fmt.Errorf("unsupported image type: %s", mime)
	}

	if reviewPath == "" {
		return "", errors.New("no review path; cannot store attachment")
	}
	dir := ReviewPathsFor(reviewPath).Attachments

	uuid, err := randomUUID()
	if err != nil {
		return "", err
	}
	filename := uuid + "." + ext
	target := filepath.Join(dir, filename)

	if err := AtomicWriteFile(target, data, 0o600); err != nil {
		return "", fmt.Errorf("write attachment: %w", err)
	}
	return filename, nil
}

func attachmentPathFor(reviewPath, filename string) (path, mime string, err error) {
	m := attachmentFilenameRE.FindStringSubmatch(filename)
	if m == nil {
		return "", "", errors.New("invalid attachment filename")
	}
	if reviewPath == "" {
		return "", "", errors.New("no review path")
	}
	mime, ok := attachmentMIMEByExt[strings.ToLower(m[2])]
	if !ok {
		return "", "", errors.New("unknown attachment extension")
	}
	return filepath.Join(ReviewPathsFor(reviewPath).Attachments, filename), mime, nil
}

// Pasted images live only inside the local hunkyard review folder, so the
// GitHub-rendered comment substitutes a "view in Hunkyard" notice.
func StripAttachmentReferences(body string) (string, int) {
	if !strings.Contains(body, "attachments/") {
		return body, 0
	}
	count := 0
	out := attachmentMarkdownRE.ReplaceAllStringFunc(body, func(match string) string {
		count++
		return ""
	})
	if count == 0 {
		return body, 0
	}
	out = strings.TrimRight(out, " \n")
	noun := "image"
	if count != 1 {
		noun = "images"
	}
	out += fmt.Sprintf("\n\n_[%d %s removed — view in Hunkyard]_", count, noun)
	return out, count
}

func StripBodyRewriter(body string) string {
	out, _ := StripAttachmentReferences(body)
	return out
}

// Drops brackets and parentheses, which would terminate the markdown image
// syntax.
func sanitizeAttachmentAltText(name string) string {
	const maxLen = 120
	var b strings.Builder
	b.Grow(len(name))
	prevSpace := false
	for _, r := range name {
		switch {
		case r < 0x20, r == 0x7f:
			continue
		case r == '[', r == ']', r == '(', r == ')':
			continue
		case r == ' ', r == '\t':
			if !prevSpace && b.Len() > 0 {
				b.WriteByte(' ')
				prevSpace = true
			}
		default:
			b.WriteRune(r)
			prevSpace = false
		}
	}
	out := strings.TrimSpace(b.String())
	if len(out) > maxLen {
		out = strings.TrimSpace(out[:maxLen])
	}
	return out
}

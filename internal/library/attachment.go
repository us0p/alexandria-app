package library

import (
	"path"
	"strings"
)

// attachmentTypes are the Library files, other than Notes, that the reader
// may show: common images and PDFs, by extension, with their content type.
var attachmentTypes = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".gif":  "image/gif",
	".webp": "image/webp",
	".avif": "image/avif",
	".bmp":  "image/bmp",
	".svg":  "image/svg+xml",
	".pdf":  "application/pdf",
}

// AttachmentType returns the content type of a file the reader may show, by
// its extension. ok is false for any other file.
func AttachmentType(p string) (contentType string, ok bool) {
	contentType, ok = attachmentTypes[strings.ToLower(path.Ext(p))]
	return contentType, ok
}

// IsImage reports whether p is an attachment shown inline as an image.
func IsImage(p string) bool {
	t, ok := AttachmentType(p)
	return ok && strings.HasPrefix(t, "image/")
}

// Hidden reports whether any element of the slash-separated path p starts
// with a dot (.alexandria, .obsidian, .git, .hidden.md…). A Scan never reads
// hidden files, and nothing hidden is served.
func Hidden(p string) bool {
	for _, el := range strings.Split(p, "/") {
		if strings.HasPrefix(el, ".") && el != "." {
			return true
		}
	}
	return false
}

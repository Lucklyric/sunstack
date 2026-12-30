package core

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Pictures that the user adds to a message in the web app. They are brought
// in parts to the host that runs the session, because a request between hosts
// has a largest size, and kept there as files that the CLI reads.

const (
	// ImageMost is the largest picture, in bytes, and ImagePartMost the
	// largest part of one: base64 twice, it still fits into one request.
	ImageMost     = 8 << 20
	ImagePartMost = 120 << 10
	// ImagesMost is how many go with one message.
	ImagesMost = 6
	imageKept  = 7 * 24 * time.Hour
)

// ImagePart is a piece of a picture: Data from byte At on, of Size bytes.
type ImagePart struct {
	ID   string `json:"id"`
	At   int    `json:"at"`
	Size int    `json:"size"`
	Data []byte `json:"data"`
}

var (
	imageIDRe  = regexp.MustCompile(`^[0-9a-f]{32}$`)
	imageTypes = map[string]string{"image/jpeg": ".jpg", "image/png": ".png", "image/gif": ".gif", "image/webp": ".webp"}
)

func imageDir() string { return filepath.Join(Home(), "images") }

// ImageType is the ending of a picture's file, from its first bytes; "" when
// it is none that the CLIs read.
func ImageType(b []byte) string { return imageTypes[http.DetectContentType(b)] }

// putImage writes the next part. The picture has its name once it is whole.
func putImage(p *ImagePart) error {
	if p == nil || !imageIDRe.MatchString(p.ID) || len(p.Data) == 0 || len(p.Data) > ImagePartMost || p.Size > ImageMost || p.At < 0 || p.At+len(p.Data) > p.Size {
		return fail(ExitUsage, "usage", "that is no part of a picture")
	}
	if p.At == 0 && ImageType(p.Data) == "" {
		return fail(ExitUsage, "not_an_image", "a picture must be a JPEG, PNG, GIF or WebP file")
	}
	if err := os.MkdirAll(imageDir(), 0o700); err != nil {
		return fail(ExitFail, "fs", "%v", err)
	}
	part, how := filepath.Join(imageDir(), p.ID+".part"), os.O_WRONLY|os.O_APPEND
	if p.At == 0 {
		dropImages()
		how |= os.O_CREATE | os.O_EXCL
	}
	f, err := os.OpenFile(part, how, 0o600)
	if err != nil {
		return fail(ExitFail, "fs", "%v", err)
	}
	st, err := f.Stat()
	if err == nil && st.Size() != int64(p.At) {
		err = fmt.Errorf("a part of the picture is missing")
	}
	if err == nil {
		_, err = f.Write(p.Data)
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err == nil && p.At+len(p.Data) == p.Size {
		var head []byte
		if head, err = os.ReadFile(part); err == nil {
			err = os.Rename(part, filepath.Join(imageDir(), p.ID+ImageType(head)))
		}
	}
	if err != nil {
		os.Remove(part)
		return fail(ExitFail, "fs", "the picture was not kept: %v", err)
	}
	return nil
}

// dropImages deletes the old ones. A session reads a picture within the turn.
func dropImages() {
	old, _ := os.ReadDir(imageDir())
	for _, e := range old {
		if st, err := e.Info(); err == nil && st.Mode().IsRegular() && time.Since(st.ModTime()) > imageKept {
			os.Remove(filepath.Join(imageDir(), e.Name()))
		}
	}
}

// imagePaths are the files of whole pictures.
func imagePaths(ids []string) ([]string, error) {
	if len(ids) > ImagesMost {
		return nil, fail(ExitUsage, "usage", "at most %d pictures go with one message", ImagesMost)
	}
	var out []string
	for _, id := range ids {
		found := ""
		if imageIDRe.MatchString(id) {
			all, _ := filepath.Glob(filepath.Join(imageDir(), id+".*"))
			if i := slices.IndexFunc(all, func(f string) bool { return !strings.HasSuffix(f, ".part") }); i >= 0 {
				found = all[i]
			}
		}
		if found == "" {
			return nil, fail(ExitFail, "no_image", "a picture is not on this host any more: add it again")
		}
		out = append(out, found)
	}
	return out, nil
}

// withImages is a message that names its pictures.
func withImages(text string, paths []string) string {
	if len(paths) == 0 {
		return text
	}
	if text == "" {
		text = "Look at the images."
	}
	return text + imagesHead + strings.Join(paths, "\n")
}

const imagesHead = "\n\nImages, to look at first:\n"

// writtenMost is how much of a message in a file a conversation shows.
const writtenMost = 20_000

// asWritten is what the user wrote, for a prompt that only names the file
// that drive put it in, as long as that file is kept.
func asWritten(prompt string) string {
	path := promptFile(strings.TrimSpace(prompt))
	if path == "" {
		return prompt
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return prompt
	}
	text, images, _ := strings.Cut(strings.TrimSpace(string(b)), imagesHead)
	if r := []rune(text); len(r) > writtenMost {
		text = string(r[:writtenMost]) + " ..."
	}
	if n := len(strings.Fields(images)); n == 1 {
		text += "\n\n[1 picture]"
	} else if n > 1 {
		text += fmt.Sprintf("\n\n[%d pictures]", n)
	}
	return maskTokens(text)
}

// TakesImages says whether a CLI is known to read the pictures of a message.
func TakesImages(tool string) bool { return cliOf(tool).withImages != nil }

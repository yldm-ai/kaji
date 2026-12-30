//go:build !js

package chatapp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/gabriel-vasile/mimetype"
)

// MaxFile is the largest file that is read from a chat or sent to one. Telegram gives a bot none that is larger.
const MaxFile = 20 << 20

// fileTimeout bounds the transfer of one file.
const fileTimeout = 2 * time.Minute

// ErrFileSize reports a file that is larger than MaxFile, or than the service takes.
var ErrFileSize = errors.New("the file is too large")

// ErrFileType reports a file of a kind that the service does not take.
var ErrFileType = errors.New("the chat does not take files of this kind")

// File is a picture, a voice message or another file that came with a message. Nothing of it is fetched before Read.
type File struct {
	// Name and MimeType are what the sender's app says, or empty.
	Name, MimeType string
	// Voice marks a voice message, and Text is what the service itself understood of it.
	Voice bool
	Text  string

	open func(ctx context.Context) (io.ReadCloser, error)
}

// NewFile describes a file that open gives when it is read.
func NewFile(name, mimeType string, voice bool, text string, open func(ctx context.Context) (io.ReadCloser, error)) File {
	return File{Name: name, MimeType: mimeType, Voice: voice, Text: text, open: open}
}

// Read fetches the file.
func (f File) Read(ctx context.Context) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, fileTimeout)
	defer cancel()
	r, err := f.open(ctx)
	if err != nil {
		return nil, withoutAddress(err)
	}
	defer r.Close()
	data, err := io.ReadAll(io.LimitReader(r, MaxFile+1))
	if err != nil {
		return nil, withoutAddress(err)
	}
	if len(data) > MaxFile {
		return nil, ErrFileSize
	}
	return data, nil
}

// Upload is a file for a chat.
type Upload struct {
	Name string
	Data []byte
}

// picture reports whether the services show the file as a photo.
func (u Upload) picture() bool {
	switch http.DetectContentType(u.Data) {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return true
	}
	return false
}

// MimeType tells what the file is from what it holds.
func (u Upload) MimeType() string { return mimetype.Detect(u.Data).String() }

func (u Upload) reader() io.Reader { return bytes.NewReader(u.Data) }

// withoutAddress leaves the address out of an error, because the addresses of files hold keys.
func withoutAddress(err error) error {
	if failed, ok := errors.AsType[*url.Error](err); ok {
		return failed.Err
	}
	return err
}

var fileClient = &http.Client{Timeout: fileTimeout}

func openAddress(ctx context.Context, address string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	resp, err := fileClient.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("the service answered with status %d", resp.StatusCode)
	}
	return resp.Body, nil
}

// audioType is the MIME type of a voice message whose service does not name one.
const audioType = "audio/ogg"

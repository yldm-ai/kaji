//go:build !js

// Package picturemaker has pictures made and edited by the service the user set up, through the Images API of OpenAI.
package picturemaker

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	_ "golang.org/x/image/webp"
)

const (
	// Timeout is how long a picture may take. Large ones take some minutes.
	Timeout = 5 * time.Minute
	// answerMaxBytes caps the answer of the service, in which a picture is a third larger than its file.
	answerMaxBytes = 96 << 20
	// MaxSources and MaxSourceBytes are what the service of OpenAI takes to edit.
	MaxSources     = 16
	MaxSourceBytes = 50 << 20
	// maxPixels keeps a picture from filling the memory when it is opened.
	maxPixels = 64 << 20
)

// Service is the service with the key that is kept for it, which is empty for one that asks for none.
type Service struct {
	URL, Model, Key string
}

// Source is a picture to edit.
type Source struct {
	Name string
	Data []byte
}

// Order says which picture to make. With sources it says what to change in them.
type Order struct {
	Prompt  string
	Size    string
	Sources []Source
}

// Picture is the file the service made, in its own format: png, jpeg, webp or gif.
type Picture struct {
	Data          []byte
	Format        string
	Width, Height int
}

// Make asks the service for one picture. It asks once, since every request may cost money.
func (s Service) Make(ctx context.Context, o Order) (Picture, error) {
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	res, err := s.ask(ctx, o)
	if err != nil {
		return Picture{}, s.explain(ctx, err)
	}
	if len(res.Data) == 0 || res.Data[0].B64JSON == "" {
		return Picture{}, errors.New("the service for pictures answered without a picture")
	}
	data, err := base64.StdEncoding.DecodeString(res.Data[0].B64JSON)
	if err != nil {
		return Picture{}, errors.New("the service for pictures sent one that cannot be read")
	}
	return Open(data)
}

func (s Service) ask(ctx context.Context, o Order) (*openai.ImagesResponse, error) {
	opts := []option.RequestOption{
		option.WithBaseURL(s.URL),
		option.WithMaxRetries(0),
		// A redirect would take the prompt and the pictures to a server the user did not name.
		option.WithHTTPClient(&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("it sends requests on to another address")
		}}),
		option.WithMiddleware(func(req *http.Request, next option.MiddlewareNext) (*http.Response, error) {
			res, err := next(req)
			if res != nil && res.Body != nil {
				res.Body = http.MaxBytesReader(nil, res.Body, answerMaxBytes)
			}
			return res, err
		}),
	}
	if s.Key != "" {
		opts = append(opts, option.WithAPIKey(s.Key))
	}
	// The client is not made with openai.NewClient, which takes keys from the environment of the daemon.
	images := openai.NewImageService(opts...)
	// The models of OpenAI always send the picture itself and refuse to be asked for it. Others would send an address to load it from.
	inline := !strings.Contains(s.Model, "gpt-image") && !strings.Contains(s.Model, "chatgpt-image")
	if len(o.Sources) == 0 {
		p := openai.ImageGenerateParams{Prompt: o.Prompt, Model: s.Model, Size: openai.ImageGenerateParamsSize(o.Size)}
		if inline {
			p.ResponseFormat = openai.ImageGenerateParamsResponseFormatB64JSON
		}
		return images.Generate(ctx, p)
	}
	p := openai.ImageEditParams{Prompt: o.Prompt, Model: s.Model, Size: openai.ImageEditParamsSize(o.Size)}
	if inline {
		p.ResponseFormat = openai.ImageEditParamsResponseFormatB64JSON
	}
	files := make([]io.Reader, 0, len(o.Sources))
	for _, src := range o.Sources {
		files = append(files, openai.File(bytes.NewReader(src.Data), src.Name, http.DetectContentType(src.Data)))
	}
	// Services that take a single picture know it by another name than a list.
	if len(files) == 1 {
		p.Image.OfFile = files[0]
	} else {
		p.Image.OfFileArray = files
	}
	return images.Edit(ctx, p)
}

// explain says what went wrong in words for the agent and the user, without the key.
func (s Service) explain(ctx context.Context, err error) error {
	var refused *openai.Error
	var tooLarge *http.MaxBytesError
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return fmt.Errorf("the service for pictures did not answer within %d minutes", int(Timeout.Minutes()))
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.As(err, &refused):
		text := cmp.Or(strings.TrimSpace(refused.Message), http.StatusText(refused.StatusCode))
		if r := []rune(text); len(r) > 500 {
			text = string(r[:500]) + "…"
		}
		err = fmt.Errorf("the service for pictures answered %d: %s", refused.StatusCode, text)
	case errors.As(err, &tooLarge):
		return errors.New("the picture is too large")
	default:
		err = fmt.Errorf("the service for pictures cannot be used: %w", err)
	}
	if s.Key == "" {
		return err
	}
	return errors.New(strings.ReplaceAll(err.Error(), s.Key, "…"))
}

// Open looks at a picture and refuses one that Kaji cannot show.
func Open(data []byte) (Picture, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return Picture{}, errors.New("this is no PNG, JPEG, WebP or GIF picture")
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > maxPixels/cfg.Height {
		return Picture{}, errors.New("the picture is too large to open")
	}
	return Picture{Data: data, Format: format, Width: cfg.Width, Height: cfg.Height}, nil
}

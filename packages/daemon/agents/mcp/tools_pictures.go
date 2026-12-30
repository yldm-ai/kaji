//go:build !js

package mcp

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/daemon/media/picturemaker"
	"github.com/yldm-ai/kaji/packages/protocol"
	"golang.org/x/image/draw"
)

// pictureShownSide is the longer side of the picture the agent sees. The file keeps its size.
const pictureShownSide = 1024

type makePictureInput struct {
	Prompt    string   `json:"prompt" jsonschema:"What the picture shows. With images, what to change in them or how to combine them"`
	Path      string   `json:"path" jsonschema:"File to write inside your working directory. Its ending follows the format the service sends"`
	Images    []string `json:"images,omitempty" jsonschema:"PNG, JPEG or WebP files inside your working directory to edit, at most 16"`
	Size      string   `json:"size,omitempty" jsonschema:"Width and height in pixels, such as 1024x1536. Left out, the service chooses"`
	Overwrite bool     `json:"overwrite,omitempty" jsonschema:"Replace a file that is already there"`
}

type makePictureResult struct {
	Path   string `json:"path"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	Bytes  int    `json:"bytes"`
}

// pictureEndings are the endings of the formats a service sends, the usual one first.
var pictureEndings = map[string][]string{"png": {".png"}, "jpeg": {".jpg", ".jpeg"}, "webp": {".webp"}, "gif": {".gif"}}

// registerPictureTools adds make_picture once the user set up a service that makes pictures.
func (s *Server) registerPictureTools(c *catalog) {
	if c.caller == "" || s.deps.Pictures == nil || !c.cfg.Pictures.Ready() {
		return
	}
	addTool(c, protocol.KajiToolGroupVisuals, &sdkmcp.Tool{
		Name:        "make_picture",
		Description: "Make a picture from a description, or edit and combine pictures, with the service the user set up for this. It writes the picture as a file in your working directory and shows it. Each call sends the description and the given pictures to that service and may cost the user money, so make only the pictures the task needs. It can take some minutes",
	}, func(ctx context.Context, _ *sdkmcp.CallToolRequest, in makePictureInput) (*sdkmcp.CallToolResult, any, error) {
		snap, ok := s.callerSnapshot(c)
		if !ok || snap.Cwd == "" {
			return nil, nil, errors.New("make_picture is only available to Kaji sessions")
		}
		service, err := s.deps.Pictures()
		if err != nil {
			return nil, nil, err
		}
		order := picturemaker.Order{Prompt: strings.TrimSpace(in.Prompt), Size: strings.TrimSpace(in.Size)}
		if order.Prompt == "" {
			return nil, nil, errors.New("prompt is required")
		}
		if len(in.Images) > picturemaker.MaxSources {
			return nil, nil, fmt.Errorf("at most %d images can be edited at once", picturemaker.MaxSources)
		}
		root, err := os.OpenRoot(snap.Cwd)
		if err != nil {
			return nil, nil, err
		}
		defer root.Close()
		name, err := pictureName(root, snap.Cwd, in.Path, in.Overwrite)
		if err != nil {
			return nil, nil, err
		}
		for _, p := range in.Images {
			src, err := pictureSource(root, snap.Cwd, p)
			if err != nil {
				return nil, nil, err
			}
			order.Sources = append(order.Sources, src)
		}
		made, err := service.Make(ctx, order)
		if err != nil {
			return nil, nil, err
		}
		if name, err = writePicture(root, name, made, in.Overwrite); err != nil {
			return nil, nil, err
		}
		res := jsonTextResult(makePictureResult{Path: name, Width: made.Width, Height: made.Height, Bytes: len(made.Data)})
		// The file is there, so a picture that cannot be shown is no failure.
		if shown, err := smallerPicture(made); err == nil {
			res.Content = append(res.Content, shown)
		}
		return res, nil, nil
	})
}

// insideDir is p relative to the session's working directory, with slashes. os.Root also refuses links that lead out of it.
func insideDir(cwd, p string) (string, error) {
	p = filepath.FromSlash(strings.TrimSpace(p))
	if filepath.IsAbs(p) {
		rel, err := filepath.Rel(cwd, p)
		if err != nil || !filepath.IsLocal(rel) {
			return "", fmt.Errorf("%s is outside of your working directory", p)
		}
		p = rel
	}
	if !filepath.IsLocal(p) || filepath.Clean(p) == "." {
		return "", fmt.Errorf("%q is no file inside your working directory", p)
	}
	return filepath.ToSlash(filepath.Clean(p)), nil
}

// pictureName is the file to write without its ending. It is looked at before the service is asked, so that nobody pays for a picture that has no place.
func pictureName(root *os.Root, cwd, p string, overwrite bool) (string, error) {
	name, err := insideDir(cwd, p)
	if err != nil {
		return "", err
	}
	if overwrite {
		return name, nil
	}
	for _, endings := range pictureEndings {
		for _, ending := range endings {
			file := withEnding(name, ending)
			if _, err := root.Lstat(file); err == nil {
				return "", fmt.Errorf("%s is already there; choose another path or set overwrite", file)
			} else if !errors.Is(err, fs.ErrNotExist) {
				return "", err
			}
		}
	}
	return name, nil
}

// withEnding gives name the ending of a picture. One it has already is replaced, other dots belong to the name.
func withEnding(name, ending string) string {
	old := path.Ext(name)
	for _, endings := range pictureEndings {
		for _, e := range endings {
			if strings.EqualFold(old, e) {
				return strings.TrimSuffix(name, old) + ending
			}
		}
	}
	return name + ending
}

func writePicture(root *os.Root, name string, p picturemaker.Picture, overwrite bool) (string, error) {
	endings := pictureEndings[p.Format]
	file := withEnding(name, endings[0])
	for _, e := range endings {
		if strings.EqualFold(path.Ext(name), e) {
			file = name
		}
	}
	if dir := path.Dir(file); dir != "." {
		if err := root.MkdirAll(dir, 0o755); err != nil {
			return "", err
		}
	}
	flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
	if overwrite {
		flags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	}
	f, err := root.OpenFile(file, flags, 0o644)
	if err != nil {
		return "", err
	}
	_, err = f.Write(p.Data)
	return file, cmp.Or(err, f.Close())
}

func pictureSource(root *os.Root, cwd, p string) (picturemaker.Source, error) {
	name, err := insideDir(cwd, p)
	if err != nil {
		return picturemaker.Source{}, err
	}
	f, err := root.Open(name)
	if err != nil {
		return picturemaker.Source{}, err
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		return picturemaker.Source{}, fmt.Errorf("%s is no file", name)
	}
	data, err := io.ReadAll(io.LimitReader(f, picturemaker.MaxSourceBytes+1))
	if err != nil {
		return picturemaker.Source{}, err
	}
	if len(data) > picturemaker.MaxSourceBytes {
		return picturemaker.Source{}, fmt.Errorf("%s is larger than %d MB", name, picturemaker.MaxSourceBytes>>20)
	}
	// Only pictures leave the computer this way, whatever a file is called.
	if _, err := picturemaker.Open(data); err != nil {
		return picturemaker.Source{}, fmt.Errorf("%s: %w", name, err)
	}
	return picturemaker.Source{Name: path.Base(name), Data: data}, nil
}

// smallerPicture is the picture as the agent sees it, small enough for every model.
func smallerPicture(p picturemaker.Picture) (*sdkmcp.ImageContent, error) {
	side := max(p.Width, p.Height)
	if side <= pictureShownSide && len(p.Data) <= 1<<20 {
		return &sdkmcp.ImageContent{Data: p.Data, MIMEType: "image/" + p.Format}, nil
	}
	img, _, err := image.Decode(bytes.NewReader(p.Data))
	if err != nil {
		return nil, err
	}
	if side > pictureShownSide {
		small := image.NewRGBA(image.Rect(0, 0, max(1, p.Width*pictureShownSide/side), max(1, p.Height*pictureShownSide/side)))
		draw.CatmullRom.Scale(small, small.Bounds(), img, img.Bounds(), draw.Src, nil)
		img = small
	}
	var out bytes.Buffer
	// Only PNG keeps the parts one can see through.
	if o, ok := img.(interface{ Opaque() bool }); ok && !o.Opaque() {
		err = png.Encode(&out, img)
		return &sdkmcp.ImageContent{Data: out.Bytes(), MIMEType: "image/png"}, err
	}
	err = jpeg.Encode(&out, img, &jpeg.Options{Quality: 85})
	return &sdkmcp.ImageContent{Data: out.Bytes(), MIMEType: "image/jpeg"}, err
}

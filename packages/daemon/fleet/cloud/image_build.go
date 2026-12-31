//go:build !js

package cloud

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

const (
	// imageTimeout bounds the work on an image once its machine runs. A provider needs minutes to save a disk of minDiskGB.
	imageTimeout = 90 * time.Minute
	// keepImages is how many images of a layer stay, as with images/build.sh.
	keepImages = 2
	// verifyPause and verifyLimit are how often and how long a build asks for its machine again while the provider checks a new account, which AWS says takes up to 4 hours.
	verifyPause = 5 * time.Minute
	verifyLimit = 6 * time.Hour
)

// notVerifiedError is a refusal of every machine until the provider has checked the account. It ends by itself.
type notVerifiedError struct{ error }

// imageBuilder is a provider at which the daemon makes the images of nodes with the credentials it stores.
type imageBuilder interface {
	imageResolver
	Pauser
	// CreateImage saves the disk of a stopped machine as an image called name of a family, such as kaji-go-amd64. Repeating it returns the same image. The ID is empty while the machine is still stopping.
	CreateImage(ctx context.Context, r Request, family, name string) (id string, err error)
	// Images lists the images of Kaji's layers in a region, newest first.
	Images(ctx context.Context, region string) ([]protocol.CloudImage, error)
	// RemoveImage deletes an image with its disk.
	RemoveImage(ctx context.Context, region, id string) error
}

// buildSpec completes the request for a machine that makes an image. It is not for work, so it has nothing that belongs to a node.
func buildSpec(s protocol.CloudNodeSpec, setup string) (protocol.CloudNodeSpec, error) {
	if !slices.Contains(protocol.CloudImageLayers, s.Image) {
		return s, fmt.Errorf("there is no image layer %q; choose one of %s", s.Image, strings.Join(protocol.CloudImageLayers, ", "))
	}
	if s.Repo != "" || s.Project != "" || setup != "" {
		return s, errors.New("an image has no repository, project or setup script")
	}
	// An image needs a disk at least as large as the one it was made from.
	s.DiskGB = cmp.Or(s.DiskGB, minDiskGB)
	s.Exclusive = true
	return s, nil
}

func builderAt(e catalogEntry, p Provider) (imageBuilder, error) {
	b, ok := p.(imageBuilder)
	if !ok {
		return nil, fmt.Errorf("the daemon cannot make images at %s; use packages/daemon/fleet/cloud/images/build.sh", e.Name)
	}
	return b, nil
}

// Images lists the images of Kaji's layers in the region of an account.
func (m *Manager) Images(ctx context.Context, req protocol.CloudImagesRequest) ([]protocol.CloudImage, error) {
	e, err := lookup(req.Provider)
	if err != nil {
		return nil, err
	}
	e, _, known := m.configured(e, req.Account)
	if !known {
		return nil, protocol.UnknownCloudAccount(e.ID, req.Account)
	}
	spec, err := e.complete(protocol.CloudNodeSpec{Provider: e.ID, Account: e.Account, Region: req.Region})
	if err != nil {
		return nil, err
	}
	p, err := m.provider(spec)
	if err != nil {
		return nil, err
	}
	b, err := builderAt(e, p)
	if err != nil {
		return nil, err
	}
	return b.Images(ctx, spec.Region)
}

// awaitVerification has a build wait while the provider checks the account, and reports whether to try again. No machine exists meanwhile, so nothing is counted.
func (m *Manager) awaitVerification(n *node, err error) bool {
	rec := m.record(n)
	if !rec.Node.Spec.BuildsImage || !errors.As(err, new(notVerifiedError)) || time.Since(rec.Node.CreatedAt) > verifyLimit {
		return false
	}
	if err := m.change(n, func(rec *store.CloudNodeRecord) {
		rec.RequestedAt = time.Time{}
		rec.Node.Detail = "The provider is still checking the account and starts no machine; trying again every " + verifyPause.String()
	}); err != nil {
		return false
	}
	return sleep(n.step, verifyPause) == nil
}

// imageLayers are what an image consists of. Tinydroid is in every one for amd64, the only architecture it has a build for.
func imageLayers(layer, arch string) []string {
	layers := provisionLayers(layer)
	if arch == amd64 {
		layers = append(layers, "android")
	}
	return layers
}

// buildImage makes an image of a machine that has its tools, and then has the machine destroyed. Each step is saved, so that a restart of the daemon goes on where it was: once sealed, the machine lets nobody in any more.
func (m *Manager) buildImage(ctx context.Context, n *node, p Provider, target sshtunnel.Target) error {
	b, ok := p.(imageBuilder)
	if !ok {
		return errors.New("the daemon cannot make images there")
	}
	ctx, cancel := context.WithTimeout(ctx, imageTimeout)
	defer cancel()
	rec := m.record(n)
	layer, req := rec.Node.Spec.Image, m.request(rec)
	if !rec.Sealed {
		m.detail(n, "Removing the keys and accounts of this machine from its disk")
		seal, cancel := context.WithTimeout(ctx, setupTimeout)
		defer cancel()
		if _, err := m.o.Run(seal, target, fileScript(provisionScript, `sudo bash "$f" seal `+nodeUser)); err != nil {
			return failedStep("clean the disk", fmt.Errorf("the disk could not be prepared for an image: %w", err))
		}
		if err := m.change(n, func(rec *store.CloudNodeRecord) { rec.Sealed = true }); err != nil {
			return err
		}
	}
	id := rec.BuiltImage
	if id == "" {
		m.detail(n, "Stopping the machine to save its disk")
		if err := b.Stop(ctx, req); err != nil {
			return failedStep("save the image", fmt.Errorf("the machine could not be stopped: %w", err))
		}
		family := strings.ReplaceAll(builtImage(layer), "{arch}", rec.Node.Arch)
		name := family + "-" + rec.Node.CreatedAt.UTC().Format("20060102150405")
		for {
			var err error
			if id, err = b.CreateImage(ctx, req, family, name); err != nil {
				return failedStep("save the image", err)
			}
			if id != "" {
				break
			}
			if err := sleep(ctx, m.o.PollInterval); err != nil {
				return failedStep("save the image", fmt.Errorf("the machine did not stop: %w", err))
			}
		}
		if err := m.change(n, func(rec *store.CloudNodeRecord) { rec.BuiltImage = id }); err != nil {
			return err
		}
	}
	m.detail(n, "Waiting until the image "+id+" is saved")
	if err := m.awaitImage(ctx, b, rec.Node, id); err != nil {
		if n.step.Err() == nil {
			clean, cancel := context.WithTimeout(n.step, requestTimeout)
			defer cancel()
			if err := b.RemoveImage(clean, rec.Node.Spec.Region, id); err != nil {
				m.o.Logger.Warn("remove an image that was not finished", "image", id, "error", err)
			}
		}
		return failedStep("save the image", err)
	}
	m.o.Logger.Info("cloud image is ready", "image", id, "layer", layer, "arch", rec.Node.Arch, "region", rec.Node.Spec.Region, "took", time.Since(rec.Node.CreatedAt).Round(time.Second))
	m.pruneImages(ctx, b, rec.Node)
	return m.condemn(n, "")
}

// awaitImage waits until nodes can start from an image.
func (m *Manager) awaitImage(ctx context.Context, b imageBuilder, n protocol.CloudNode, id string) error {
	var last error
	for {
		images, err := b.Images(ctx, n.Spec.Region)
		if last = err; err == nil {
			// A new image can be missing from the list for a moment.
			if i := slices.IndexFunc(images, func(i protocol.CloudImage) bool { return i.ID == id }); i >= 0 {
				switch images[i].State {
				case protocol.CloudImageReady:
					return nil
				case protocol.CloudImagePending:
				default:
					return fmt.Errorf("the provider could not save the image %s: %s", id, cmp.Or(images[i].Error, images[i].State))
				}
			}
		}
		if err := sleep(ctx, m.o.PollInterval); err != nil {
			return fmt.Errorf("the image %s was not ready in time: %w", id, cmp.Or(last, err))
		}
	}
}

// pruneImages removes the images that newer ones of their layer have replaced. The new image is good without it.
func (m *Manager) pruneImages(ctx context.Context, b imageBuilder, n protocol.CloudNode) {
	images, err := b.Images(ctx, n.Spec.Region)
	if err != nil {
		m.o.Logger.Warn("list old cloud images", "error", err)
		return
	}
	kept := 0
	for _, i := range images {
		if i.Layer != n.Spec.Image || i.Arch != n.Arch || i.State != protocol.CloudImageReady {
			continue
		}
		if kept++; kept <= keepImages {
			continue
		}
		if err := b.RemoveImage(ctx, n.Spec.Region, i.ID); err != nil {
			m.o.Logger.Warn("remove an old cloud image", "image", i.ID, "error", err)
		}
	}
}

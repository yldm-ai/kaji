//go:build !js

package cloud

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// CreateImage makes an image with the tag that ResolveImage looks for. The name is unique in a region, so a request that is repeated finds the image of the first one.
func (a awsCloud) CreateImage(ctx context.Context, r Request, family, name string) (string, error) {
	found, err := a.instances(ctx, r)
	if err != nil {
		return "", err
	}
	if len(found) != 1 || found[0].State == nil {
		return "", errors.New("the machine that the image is made from is gone")
	}
	switch found[0].State.Name {
	case ec2types.InstanceStateNameStopped:
	case ec2types.InstanceStateNameStopping, ec2types.InstanceStateNameRunning:
		return "", nil
	default:
		return "", errors.New("the machine that the image is made from is " + string(found[0].State.Name))
	}
	c := a.ec2(r.Spec.Region)
	tags := []ec2types.Tag{{Key: aws.String("Name"), Value: aws.String(name)}, {Key: aws.String(awsImageTag), Value: aws.String(family)}}
	out, err := c.CreateImage(ctx, &ec2.CreateImageInput{
		InstanceId: found[0].InstanceId, Name: aws.String(name), Description: aws.String("Kaji cloud node, layer " + r.Spec.Image),
		TagSpecifications: []ec2types.TagSpecification{{ResourceType: ec2types.ResourceTypeImage, Tags: tags}, {ResourceType: ec2types.ResourceTypeSnapshot, Tags: tags}},
	})
	if awsCode(err) == "InvalidAMIName.Duplicate" {
		same, findErr := c.DescribeImages(ctx, &ec2.DescribeImagesInput{Owners: []string{"self"}, Filters: []ec2types.Filter{{Name: aws.String("name"), Values: []string{name}}}})
		if findErr == nil && len(same.Images) == 1 {
			return aws.ToString(same.Images[0].ImageId), nil
		}
		return "", errors.Join(err, findErr)
	}
	if err != nil {
		return "", err
	}
	return aws.ToString(out.ImageId), nil
}

func (a awsCloud) Images(ctx context.Context, region string) ([]protocol.CloudImage, error) {
	pages := ec2.NewDescribeImagesPaginator(a.ec2(region), &ec2.DescribeImagesInput{Owners: []string{"self"}, Filters: []ec2types.Filter{{Name: aws.String("tag-key"), Values: []string{awsImageTag}}}})
	images := []protocol.CloudImage{}
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		for _, i := range page.Images {
			family := ""
			for _, t := range i.Tags {
				if aws.ToString(t.Key) == awsImageTag {
					family = aws.ToString(t.Value)
				}
			}
			arch := ubuntuArch(string(i.Architecture))
			// The tag can also be on an image of the user, which is none of Kaji's layers.
			layer, ok := strings.CutSuffix(strings.TrimPrefix(family, "kaji-"), "-"+arch)
			if !ok || !slices.Contains(protocol.CloudImageLayers, layer) {
				continue
			}
			image := protocol.CloudImage{ID: aws.ToString(i.ImageId), Name: aws.ToString(i.Name), Layer: layer, Arch: arch, Region: region, State: string(i.State)}
			switch i.State {
			case ec2types.ImageStateAvailable:
				image.State = protocol.CloudImageReady
			case ec2types.ImageStatePending:
				image.State = protocol.CloudImagePending
			}
			if i.StateReason != nil {
				image.Error = aws.ToString(i.StateReason.Message)
			}
			image.CreatedAt, _ = time.Parse(time.RFC3339, aws.ToString(i.CreationDate))
			images = append(images, image)
		}
	}
	slices.SortStableFunc(images, func(x, y protocol.CloudImage) int { return y.CreatedAt.Compare(x.CreatedAt) })
	return images, nil
}

func (a awsCloud) RemoveImage(ctx context.Context, region, id string) error {
	_, err := a.ec2(region).DeregisterImage(ctx, &ec2.DeregisterImageInput{ImageId: aws.String(id), DeleteAssociatedSnapshots: aws.Bool(true)})
	return err
}

package command

import (
	"context"
	"errors"
	"fmt"

	"sieve/sieve/domain"
)

// MetadataCommand re-evaluates the title, summary and tags of any container that has a namer. An
// invocation that names a part of a container, as a notebook's page, names the container.
type MetadataCommand struct {
	namers   map[domain.ContainerKind]domain.ContainerNamer
	resolver domain.NodeResolver
}

func NewMetadataCommand(namers map[domain.ContainerKind]domain.ContainerNamer, resolver domain.NodeResolver) *MetadataCommand {
	return &MetadataCommand{namers: namers, resolver: resolver}
}

func (c *MetadataCommand) Name() string { return "metadata" }
func (c *MetadataCommand) Description() string {
	return "Re-evaluate the open note or chat's title, summary and tags"
}
func (c *MetadataCommand) Family() string     { return FamilyAI }
func (c *MetadataCommand) ResultKind() string { return "" }

func (c *MetadataCommand) Build(_ string, ctx Context) (Job, error) {
	inv := NewInvocationContext("", ctx, c.resolver)
	addr, ok, err := inv.TargetAddress()
	if err != nil {
		return Job{}, fmt.Errorf("/metadata: %w", err)
	}
	if !ok {
		return Job{}, fmt.Errorf("/metadata needs a container — the invocation carried none")
	}
	if addr.Container != "" {
		ctx.Address, ctx.DocUUID = "", addr.Container
		inv = NewInvocationContext("", ctx, c.resolver)
	}
	desc, err := inv.Resolve()
	if err != nil {
		if errors.Is(err, domain.ErrNodeNotFound) {
			return Job{}, fmt.Errorf("/metadata: this has nothing to name")
		}
		return Job{}, fmt.Errorf("/metadata: %w", err)
	}
	namer, ok := c.namers[domain.ContainerKind(desc.Kind)]
	if !ok || namer == nil {
		return Job{}, fmt.Errorf("/metadata: this has nothing to name")
	}

	targetUUID := addr.Container
	if targetUUID == "" {
		targetUUID = desc.ID
	}
	return Job{
		Label:   "/metadata",
		Pending: nil,
		Work: func() (Block, error) {
			if err := namer.NameNow(context.Background(), targetUUID); err != nil {
				return Block{}, fmt.Errorf("/metadata: %s", namer.Refusal(err))
			}
			return Block{}, nil
		},
	}, nil
}

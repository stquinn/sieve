package processors

import (
	"fmt"
	"path/filepath"
	"strings"

	"sieve/logger"
	"sieve/sieve/block"
	"sieve/sieve/domain"
	"sieve/sieve/protocol"
)

// documentAssets writes a block's binary payload into the container that holds
// it. The AssetsPort chooses a minted asset's key, keeps the file with its owner
// and attaches it to the ownership graph. Every kind that
// ingests bytes places them through here.
type documentAssets struct {
	svc block.BlockServices
	// kind names the owner in the log line, so a save can still be traced to the
	// block flavour that asked for it.
	kind string
}

// mint saves data as a NEW asset of container uuid and returns the absolute sieve
// address (sieve://{uuid}/{key}) a block stores. The key is chosen by
// AssetsPort.Mint from preferredName — the name the bytes arrived under, or ""
// when they had none — and is never renamed afterwards.
func (a documentAssets) mint(uuid, preferredName string, data []byte) (string, error) {
	if a.svc.Assets == nil {
		return "", fmt.Errorf("%s: no asset service wired", a.kind)
	}
	logger.Info(a.kind+": saving asset", "name", preferredName, "uuid", uuid, "bytes", len(data))
	key, err := a.svc.Assets.Mint(uuid, preferredName, data)
	if err != nil {
		return "", err
	}
	return domain.NewLeafAddress(uuid, key).String(), nil
}

// read returns the bytes of the asset addr names.
func (a documentAssets) read(addr domain.Address) ([]byte, error) {
	if a.svc.Assets == nil {
		return nil, fmt.Errorf("%s: no asset service wired", a.kind)
	}
	data, err := a.svc.Assets.ServeAssetData(addr.Container, addr.Leaf)
	if err != nil {
		return nil, fmt.Errorf("%s: read %s: %w", a.kind, addr, err)
	}
	return data, nil
}

// copy mints the bytes of the asset src names as a new asset of document uuid,
// keyed from preferredName (see mint), and returns the new asset's absolute
// address.
// It copies even when src is already in uuid: every block holds its own asset.
func (a documentAssets) copy(src domain.Address, uuid, preferredName string) (string, error) {
	data, err := a.read(src)
	if err != nil {
		return "", err
	}
	return a.mint(uuid, preferredName, data)
}

// filename recovers the bare asset key from a stored src: the (decoded) leaf of
// an absolute sieve address, else the last path segment of a relative /{key}, a
// served route or a legacy `.assets/` filename.
func (a documentAssets) filename(src string) string {
	src = strings.TrimSpace(src)
	if addr, err := domain.ParseAddress(src); err == nil {
		return addr.Leaf
	}
	trimmed := strings.TrimPrefix(src, ".assets/")
	if trimmed == "" {
		return ""
	}
	return filepath.Base(trimmed)
}

// url is the served route the document renders an asset through, spelled the same
// way for both kinds that hold bytes. An http(s) src is already one; a src that
// is not an asset reference has no route, and yields "". An export writes the
// route back as the asset's address (block.DocView).
func (a documentAssets) url(uuid, src string) string {
	src = strings.TrimSpace(src)
	if src == "" {
		return ""
	}
	if strings.HasPrefix(src, "http://") || strings.HasPrefix(src, "https://") {
		return src
	}
	base := domain.Address{}
	if uuid != "" {
		base = domain.NewContainerAddress(uuid)
	}
	addr, err := domain.ResolveAssetReference(src, base)
	if err != nil {
		return ""
	}
	return string(protocol.NewAssetURL(addr))
}

package domain

import "errors"

// AssetType groups uploaded files. Key pattern: "<type>/<uuid>.webp", served
// at "/uploads/<type>/<uuid>.webp". S3 uses the same key (without /uploads).
type AssetType string

const (
	AssetAvatar   AssetType = "avatar"
	AssetProduct  AssetType = "product"
	AssetDocument AssetType = "document"
	AssetLogo     AssetType = "logo"
)

// Enabled reports whether this type can be uploaded now.
// Avatar only for now; flip product/document/logo to true to enable them.
func (t AssetType) Enabled() bool {
	return t == AssetAvatar
}

// MaxDimension is the longest side (px) of the converted WebP.
// 0 means no limit: the original resolution is kept.
// Only avatars are downscaled (512).
func (t AssetType) MaxDimension() int {
	switch t {
	case AssetAvatar:
		return 512
	default:
		return 0
	}
}

const (
	// MaxUploadBytes is the multipart limit per file (8 MiB).
	MaxUploadBytes = 8 << 20
	// MaxSVGBytes caps SVGs to keep the rasterizer cheap (2 MiB).
	MaxSVGBytes = 2 << 20
)

var (
	ErrUnsupportedAssetType = errors.New("asset type is not supported yet")
	ErrUnsupportedMedia     = errors.New("unsupported file format (jpg, webp, svg)")
	ErrAssetTooLarge        = errors.New("file is too large")
)

type Asset struct {
	Key  string `json:"key"`
	URL  string `json:"url"`
	Type string `json:"type"`
	Size int64  `json:"size"`
}

package domain

import "errors"

// AssetType mengelompokkan file upload. Pola key:
// "<type>/<uuid>.webp", disajikan di "/uploads/<type>/<uuid>.webp".
// S3 memakai key yang sama (tanpa prefix /uploads).
type AssetType string

const (
	AssetAvatar   AssetType = "avatar"
	AssetProduct  AssetType = "product"
	AssetDocument AssetType = "document"
	AssetLogo     AssetType = "logo"
)

// Enabled menandai tipe yang boleh diupload saat ini.
// Avatar dulu; product/document/logo tinggal ubah jadi true.
func (t AssetType) Enabled() bool {
	return t == AssetAvatar
}

// MaxDimension adalah sisi terpanjang (px) hasil konversi WebP.
// 0 berarti tanpa batas: resolusi asli dipertahankan.
// Hanya avatar yang di-downscale (512); tipe lain menyimpan resolusi asli.
func (t AssetType) MaxDimension() int {
	switch t {
	case AssetAvatar:
		return 512
	default:
		return 0
	}
}

const (
	// MaxUploadBytes batas multipart per file (8 MiB).
	MaxUploadBytes = 8 << 20
	// MaxSVGBytes batas khusus SVG agar rasterizer tidak berat (2 MiB).
	MaxSVGBytes = 2 << 20
)

var (
	ErrUnsupportedAssetType = errors.New("tipe aset belum didukung")
	ErrUnsupportedMedia     = errors.New("format berkas tidak didukung (jpg, webp, svg)")
	ErrAssetTooLarge        = errors.New("berkas terlalu besar")
)

type Asset struct {
	Key  string `json:"key"`
	URL  string `json:"url"`
	Type string `json:"type"`
	Size int64  `json:"size"`
}

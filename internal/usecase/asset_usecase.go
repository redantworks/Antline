package usecase

import (
	"context"
	"strings"

	"github.com/google/uuid"

	"github.com/redantworks/redantworks-go-boilerplate/internal/asset"
	"github.com/redantworks/redantworks-go-boilerplate/internal/domain"
	"github.com/redantworks/redantworks-go-boilerplate/internal/storage"
)

type AssetUsecase struct {
	store storage.Storage
}

func NewAssetUsecase(store storage.Storage) *AssetUsecase {
	return &AssetUsecase{store: store}
}

// Upload mengonversi berkas ke WebP lalu menyimpannya.
// Key hasil: "<type>/<uuid>.webp".
func (uc *AssetUsecase) Upload(ctx context.Context, typ, filename string, data []byte) (*domain.Asset, error) {
	if len(data) == 0 {
		return nil, domain.ErrInvalidInput
	}
	if len(data) > domain.MaxUploadBytes {
		return nil, domain.ErrAssetTooLarge
	}
	t := domain.AssetType(strings.ToLower(strings.TrimSpace(typ)))
	if !t.Enabled() {
		return nil, domain.ErrUnsupportedAssetType
	}

	converted, err := asset.ToWebP(data, filename, t.MaxDimension())
	if err != nil {
		return nil, err
	}

	key := string(t) + "/" + uuid.NewString() + ".webp"
	if err := uc.store.Put(ctx, key, converted, "image/webp"); err != nil {
		return nil, err
	}
	return &domain.Asset{
		Key:  key,
		URL:  uc.store.URL(key),
		Type: string(t),
		Size: int64(len(converted)),
	}, nil
}

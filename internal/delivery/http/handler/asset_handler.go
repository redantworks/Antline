package handler

import (
	"io"
	"net/http"

	"github.com/redantworks/antline/internal/domain"
	"github.com/redantworks/antline/internal/usecase"
)

type AssetHandler struct {
	assets *usecase.AssetUsecase
}

func NewAssetHandler(assets *usecase.AssetUsecase) *AssetHandler {
	return &AssetHandler{assets: assets}
}

// Upload accepts multipart: field "type" (e.g. avatar) + field "file".
// The file is converted to WebP on the server before it is stored.
func (h *AssetHandler) Upload(w http.ResponseWriter, r *http.Request) {
	// Cap the body slightly above the limit so that rejection stays cheap.
	r.Body = http.MaxBytesReader(w, r.Body, domain.MaxUploadBytes+1<<20)
	if err := r.ParseMultipartForm(domain.MaxUploadBytes + 1<<20); err != nil {
		Fail(w, domain.ErrAssetTooLarge)
		return
	}
	f, hdr, err := r.FormFile("file")
	if err != nil {
		Fail(w, domain.ErrInvalidInput)
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, domain.MaxUploadBytes+1))
	if err != nil {
		Fail(w, err)
		return
	}
	out, err := h.assets.Upload(r.Context(), r.FormValue("type"), hdr.Filename, data)
	if err != nil {
		Fail(w, err)
		return
	}
	Created(w, out)
}

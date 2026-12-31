package handler

import (
	"io"
	"net/http"

	"github.com/redantworks/redantworks-go-boilerplate/internal/domain"
	"github.com/redantworks/redantworks-go-boilerplate/internal/usecase"
)

type AssetHandler struct {
	assets *usecase.AssetUsecase
}

func NewAssetHandler(assets *usecase.AssetUsecase) *AssetHandler {
	return &AssetHandler{assets: assets}
}

// Upload menerima multipart: field "type" (mis. avatar) + field "file".
// Berkas dikonversi ke WebP di server sebelum disimpan.
func (h *AssetHandler) Upload(w http.ResponseWriter, r *http.Request) {
	// Batasi body sedikit di atas batas agar penolakan tetap murah.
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

package httpapi

import "net/http"

func RegisterHealth(mux *http.ServeMux) {
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		JSON(w, http.StatusOK, map[string]string{
			"status":       "ok",
			"pdf_renderer": "electron-print",
		})
	})
}

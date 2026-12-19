package api

import "net/http"

func writeNoStoreData(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Cache-Control", "no-store")
	writeData(w, status, data)
}

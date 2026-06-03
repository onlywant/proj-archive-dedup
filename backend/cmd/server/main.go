package main

import (
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"gov-research-archive-dedup/backend/internal/app"
)

func main() {
	wd, err := os.Getwd()
	if err != nil {
		log.Fatal(err)
	}
	root := wd
	if strings.HasSuffix(filepath.Clean(wd), string(filepath.Separator)+"backend") {
		root = filepath.Dir(wd)
	}
	application, err := app.New(root)
	if err != nil {
		log.Fatal(err)
	}
	addr := application.Settings.AppHost + ":" + application.Settings.AppPort
	log.Printf("backend listening on %s", addr)
	log.Fatal(http.ListenAndServe(addr, application.Handler))
}

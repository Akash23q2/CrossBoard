package main

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSanitizePathUsesConfiguredRoot(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "nested"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	configState.Lock()
	previous := configState.config
	configState.config.FileBrowserDir = root
	configState.Unlock()
	t.Cleanup(func() {
		configState.Lock()
		configState.config = previous
		configState.Unlock()
	})

	if got, err := sanitizePath(""); err != nil || got != root {
		t.Fatalf("sanitizePath(root) = %q, %v; want %q, nil", got, err, root)
	}
	if got, err := sanitizePath("nested"); err != nil || got != filepath.Join(root, "nested") {
		t.Fatalf("sanitizePath(nested) = %q, %v", got, err)
	}
	if _, err := sanitizePath("../" + filepath.Base(outside)); err == nil {
		t.Fatal("sanitizePath accepted traversal outside the configured root")
	}
	if err := os.Symlink(outside, filepath.Join(root, "outside-link")); err == nil {
		if _, err := sanitizePath("outside-link/secret.txt"); err == nil {
			t.Fatal("sanitizePath followed a symlink outside the configured root")
		}
	}
}

func TestNestedFileBrowserSupportsListingUploadAndDownload(t *testing.T) {
	root := t.TempDir()
	nested := filepath.Join(root, "child", "nested")
	if err := os.MkdirAll(nested, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nested, "existing.txt"), []byte("nested file"), 0600); err != nil {
		t.Fatal(err)
	}
	configState.Lock()
	previous := configState.config
	configState.config.FileBrowserDir = root
	configState.Unlock()
	t.Cleanup(func() {
		configState.Lock()
		configState.config = previous
		configState.Unlock()
	})

	listRequest := httptest.NewRequest(http.MethodGet, "/listfiles?folder=child/nested", nil)
	listResponse := httptest.NewRecorder()
	listFiles(listResponse, listRequest)
	if listResponse.Code != http.StatusOK {
		t.Fatalf("nested listing status = %d, want %d: %s", listResponse.Code, http.StatusOK, listResponse.Body.String())
	}
	for _, want := range []string{"existing.txt", `browseFiles(&#34;child&#34;)`} {
		if !strings.Contains(listResponse.Body.String(), want) {
			t.Errorf("nested listing is missing %q: %s", want, listResponse.Body.String())
		}
	}

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", "uploaded.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write([]byte("uploaded into nested folder")); err != nil {
		t.Fatal(err)
	}
	if err := writer.WriteField("folder", "child/nested"); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	uploadRequest := httptest.NewRequest(http.MethodPost, "/uploadfile", &body)
	uploadRequest.Header.Set("Content-Type", writer.FormDataContentType())
	uploadResponse := httptest.NewRecorder()
	uploadFile(uploadResponse, uploadRequest)
	if uploadResponse.Code != http.StatusOK {
		t.Fatalf("nested upload status = %d, want %d: %s", uploadResponse.Code, http.StatusOK, uploadResponse.Body.String())
	}
	if got, err := os.ReadFile(filepath.Join(nested, "uploaded.txt")); err != nil || string(got) != "uploaded into nested folder" {
		t.Fatalf("nested uploaded file = %q, %v", got, err)
	}

	downloadRequest := httptest.NewRequest(http.MethodGet, "/getfile/child/nested/existing.txt", nil)
	downloadResponse := httptest.NewRecorder()
	getFile(downloadResponse, downloadRequest)
	if downloadResponse.Code != http.StatusOK || downloadResponse.Body.String() != "nested file" {
		t.Fatalf("nested download = (%d, %q), want (200, nested file)", downloadResponse.Code, downloadResponse.Body.String())
	}
}

func TestListFilesUsesConfiguredRootAndEscapesNames(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "notes & draft.txt"), []byte("text"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".secret"), []byte("hidden"), 0600); err != nil {
		t.Fatal(err)
	}
	configState.Lock()
	previous := configState.config
	configState.config.FileBrowserDir = root
	configState.config.ShowHiddenFiles = false
	configState.Unlock()
	t.Cleanup(func() {
		configState.Lock()
		configState.config = previous
		configState.Unlock()
	})

	request := httptest.NewRequest(http.MethodGet, "/listfiles?folder=.", nil)
	response := httptest.NewRecorder()
	listFiles(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("list files status = %d, want %d: %s", response.Code, http.StatusOK, response.Body.String())
	}
	for _, want := range []string{"notes &amp; draft.txt", "notes%20&amp;%20draft.txt"} {
		if !strings.Contains(response.Body.String(), want) {
			t.Errorf("file listing is missing %q: %s", want, response.Body.String())
		}
	}
	if strings.Contains(response.Body.String(), ".secret") {
		t.Fatal("hidden file appeared while show_hidden_files is disabled")
	}

	configState.Lock()
	configState.config.ShowHiddenFiles = true
	configState.Unlock()
	response = httptest.NewRecorder()
	listFiles(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), ".secret") {
		t.Fatalf("hidden file should be listed when enabled; status=%d body=%s", response.Code, response.Body.String())
	}
}

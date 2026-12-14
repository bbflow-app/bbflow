package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"bbflow/internal/history"
	"bbflow/internal/protocol"
)

// Upload uses the same verified connection and upload endpoint as other clients.
func (t Target) Upload(session history.SessionID, path string) (protocol.Attachment, error) {
	var file protocol.Attachment
	saved, err := t.current()
	if err != nil {
		return file, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return file, err
	}
	if !info.Mode().IsRegular() || info.Size() > 32<<20 {
		return file, errors.New("attach a regular file up to 32 MiB")
	}
	f, err := os.Open(path)
	if err != nil {
		return file, err
	}
	defer f.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	q := url.Values{"session": {string(session)}, "name": {filepath.Base(path)}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+address(saved)+protocol.UploadPath+"?"+q.Encode(), f)
	if err != nil {
		return file, err
	}
	req.ContentLength = info.Size()
	req.Header.Set(protocol.ProtocolHeader, saved.Protocol)
	req.Header.Set(protocol.InstanceHeader, saved.Instance)
	req.Header.Set("Content-Type", mime.TypeByExtension(filepath.Ext(path)))
	httpClient, release, err := verifiedHTTP(ctx, saved)
	if err != nil {
		return file, err
	}
	defer release()
	res, err := httpClient.Do(req)
	if err != nil {
		return file, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		return file, fmt.Errorf("upload %s: %s", res.Status, strings.TrimSpace(string(data)))
	}
	err = json.NewDecoder(res.Body).Decode(&file)
	return file, err
}

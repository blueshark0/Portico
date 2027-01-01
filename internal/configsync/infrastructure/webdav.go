package infrastructure

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"
	"time"

	configsyncapp "portico/internal/configsync/application"
	configsyncdomain "portico/internal/configsync/domain"
)

type WebDAVClient struct {
	client *http.Client
}

var errDirectoryMissing = errors.New("sync_endpoint")

func NewWebDAVClient() *WebDAVClient {
	return &WebDAVClient{
		client: &http.Client{Timeout: 2 * time.Minute, CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 || req.URL.Host != via[0].URL.Host || req.URL.Scheme != via[0].URL.Scheme || req.Method != via[0].Method {
				return http.ErrUseLastResponse
			}
			return nil
		}},
	}
}

func (c *WebDAVClient) TestConnection(ctx context.Context, settings configsyncdomain.SyncSettings) error {
	_, err := c.List(ctx, settings)
	return err
}

func (c *WebDAVClient) List(ctx context.Context, settings configsyncdomain.SyncSettings) ([]string, error) {
	files, err := c.listDirectory(ctx, settings, settings.RemotePath, "1")
	if errors.Is(err, errDirectoryMissing) && settings.RemotePath != "/" {
		_, err = c.listDirectory(ctx, settings, "/", "0")
	}
	return files, err
}

func (c *WebDAVClient) listDirectory(ctx context.Context, settings configsyncdomain.SyncSettings, dir, depth string) ([]string, error) {
	resp, err := c.doRequest(ctx, settings, "PROPFIND", dir, strings.NewReader(`<?xml version="1.0" encoding="utf-8"?><propfind xmlns="DAV:"><prop><resourcetype/></prop></propfind>`), map[string]string{"Depth": depth, "Content-Type": "application/xml"})
	if err != nil {
		return nil, fmt.Errorf("连接 WebDAV 服务器失败: %w", err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNotFound:
		return nil, errDirectoryMissing
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil, errors.New("sync_credentials")
	case http.StatusMultiStatus, http.StatusOK:
	default:
		return nil, fmt.Errorf("连接 WebDAV 服务器失败: %s", resp.Status)
	}
	var listing struct {
		XMLName   xml.Name `xml:"multistatus"`
		Responses []struct {
			Href       string    `xml:"href"`
			Status     string    `xml:"status"`
			Collection *struct{} `xml:"propstat>prop>resourcetype>collection"`
		} `xml:"response"`
	}
	if err = xml.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&listing); err != nil {
		return nil, errors.New("sync_listing")
	}
	var files []string
	for _, item := range listing.Responses {
		if item.Status != "" && !strings.Contains(item.Status, " 2") {
			return nil, errors.New("sync_listing")
		}
		if item.Collection != nil {
			continue
		}
		target, e := url.Parse(item.Href)
		if e != nil || strings.HasSuffix(target.Path, "/") {
			continue
		}
		name := path.Base(target.Path)
		if strings.HasPrefix(name, "portico.config.") && strings.HasSuffix(name, ".enc.json") {
			files = append(files, name)
		}
	}
	slices.Sort(files)
	return slices.Compact(files), nil
}

func (c *WebDAVClient) Upload(ctx context.Context, settings configsyncdomain.SyncSettings, filename string, payload []byte) error {
	if err := c.ensureRemoteDir(ctx, settings); err != nil {
		return err
	}
	resp, err := c.doRequest(ctx, settings, http.MethodPut, path.Join(settings.RemotePath, filename), bytes.NewReader(payload), map[string]string{
		"Content-Type":  "application/json",
		"If-None-Match": "*",
	})
	if err != nil {
		return fmt.Errorf("上传云端配置失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return errors.New("sync_credentials")
	}
	if resp.StatusCode == http.StatusPreconditionFailed || resp.StatusCode == http.StatusConflict {
		return configsyncapp.ErrStale
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("上传云端配置失败: %s", resp.Status)
	}
	return nil
}

func (c *WebDAVClient) Download(ctx context.Context, settings configsyncdomain.SyncSettings, filename string) ([]byte, error) {
	resp, err := c.doRequest(ctx, settings, http.MethodGet, path.Join(settings.RemotePath, filename), nil, nil)
	if err != nil {
		return nil, fmt.Errorf("下载云端配置失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, configsyncapp.ErrRemoteSnapshotNotFound
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, errors.New("sync_credentials")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("下载云端配置失败: %s", resp.Status)
	}
	if resp.ContentLength > configsyncdomain.MaxSnapshotBytes {
		return nil, configsyncapp.ErrOversize
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, configsyncdomain.MaxSnapshotBytes+1))
	if len(data) > configsyncdomain.MaxSnapshotBytes {
		return nil, configsyncapp.ErrOversize
	}
	return data, err
}

func (c *WebDAVClient) ensureRemoteDir(ctx context.Context, settings configsyncdomain.SyncSettings) error {
	var missing []string
	for dir := path.Join("/", settings.RemotePath); dir != "/"; dir = path.Dir(dir) {
		_, err := c.listDirectory(ctx, settings, dir, "0")
		if err == nil {
			break
		}
		if !errors.Is(err, errDirectoryMissing) {
			return err
		}
		missing = append(missing, dir)
	}
	for _, current := range slices.Backward(missing) {
		resp, err := c.doRequest(ctx, settings, "MKCOL", current, nil, nil)
		if err != nil {
			return fmt.Errorf("创建云端目录失败: %w", err)
		}
		resp.Body.Close()
		switch resp.StatusCode {
		case http.StatusCreated, http.StatusMethodNotAllowed, http.StatusOK:
		default:
			if resp.StatusCode < 200 || resp.StatusCode >= 300 {
				return fmt.Errorf("创建云端目录失败: %s", resp.Status)
			}
		}
	}
	return nil
}

func (c *WebDAVClient) doRequest(
	ctx context.Context,
	settings configsyncdomain.SyncSettings,
	method string,
	remotePath string,
	body io.Reader,
	headers map[string]string,
) (*http.Response, error) {
	target, err := buildRemoteURL(settings.Endpoint, remotePath)
	if err != nil {
		return nil, err
	}
	if method == "PROPFIND" {
		u, _ := url.Parse(target)
		u.Path = strings.TrimSuffix(u.Path, "/") + "/"
		target = u.String()
	}
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(settings.Username, settings.AppPassword)
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	return c.client.Do(req)
}

func buildRemoteURL(endpoint, remotePath string) (string, error) {
	base, err := url.Parse(endpoint)
	if err != nil {
		return "", fmt.Errorf("WebDAV 服务器地址无效: %w", err)
	}
	if base.Scheme == "" || base.Host == "" {
		return "", fmt.Errorf("WebDAV 服务器地址无效")
	}
	base.Path = path.Join(base.Path, remotePath)
	return base.String(), nil
}

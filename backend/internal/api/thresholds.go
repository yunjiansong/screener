package api

import (
	"encoding/json"
	"io"
	"mime"
	"net"
	"net/http"
	"reflect"
	"strconv"

	"stockscreener/internal/config"
)

// This is a single-user desktop service. Do not expose administrative routes
// to remote clients when the listener is changed to a LAN address.
func localAdmin(next http.HandlerFunc) http.HandlerFunc {
	protection := http.NewCrossOriginProtection()
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		peer, _, err := net.SplitHostPort(r.RemoteAddr)
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		if err != nil || !net.ParseIP(peer).IsLoopback() ||
			(host != "localhost" && !net.ParseIP(host).IsLoopback()) || protection.Check(r) != nil {
			http.Error(w, "仅允许从本机选股系统管理筛选阈值", http.StatusForbidden)
			return
		}
		next(w, r)
	}
}

type thresholdSettings struct {
	Values   config.Thresholds `json:"values"`
	Defaults config.Thresholds `json:"defaults"`
	Revision string            `json:"revision"`
}

func settingsFor(v config.Thresholds, revision int64) thresholdSettings {
	return thresholdSettings{v, config.Default().Thresholds(), strconv.FormatInt(revision, 10)}
}

func (s *Server) getThresholds(w http.ResponseWriter, r *http.Request) {
	cfg, version, err := s.st.ScreenConfig(s.cfg)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, settingsFor(cfg.Thresholds(), version))
}

type thresholdUpdate struct {
	Values   config.Thresholds `json:"values"`
	Revision string            `json:"revision"`
}

// Require the complete numeric form. A missing or null number must not
// silently become zero (a valid value for many limits). Compare decoded JSON
// objects so field order and equivalent number formats do not matter.
func decodeThresholds(raw []byte) (thresholdUpdate, bool) {
	var update thresholdUpdate
	if err := json.Unmarshal(raw, &update); err != nil {
		return update, false
	}
	encoded, err := json.Marshal(update)
	var sent, expected any
	return update, err == nil && json.Unmarshal(raw, &sent) == nil &&
		json.Unmarshal(encoded, &expected) == nil && reflect.DeepEqual(sent, expected)
}

func (s *Server) putThresholds(w http.ResponseWriter, r *http.Request) {
	if typ, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); typ != "application/json" {
		http.Error(w, "请使用 JSON 提交阈值", http.StatusUnsupportedMediaType)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<10))
	if err != nil {
		http.Error(w, "配置请求无效或过大", http.StatusBadRequest)
		return
	}
	update, valid := decodeThresholds(raw)
	version, err := strconv.ParseInt(update.Revision, 10, 64)
	if !valid || err != nil || version < 0 {
		http.Error(w, "请提交完整的三关筛选阈值和版本号", http.StatusBadRequest)
		return
	}
	if err := update.Values.Validate(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	saved, err := s.st.SetThresholds(update.Values, version)
	if err != nil {
		fail(w, err)
		return
	}
	if !saved {
		http.Error(w, "阈值已被其他窗口修改，请重新加载后再保存", http.StatusConflict)
		return
	}
	writeJSON(w, settingsFor(update.Values, version+1))
}

// Keep the config read endpoint current without disclosing the SEC contact
// or the local filesystem layout.
func (s *Server) getScreenConfig(w http.ResponseWriter, _ *http.Request) {
	cfg, _, err := s.st.ScreenConfig(s.cfg)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, cfg.Thresholds())
}

package main

import (
	"encoding/json"
	"fmt"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

type deviceAppView struct {
	Name    string `json:"name"`
	Package string `json:"package"`
	IconSrc string `json:"icon_src,omitempty"`
}

func snapshotDeviceApps() []deviceApp {
	pairedDevice.RLock()
	defer pairedDevice.RUnlock()
	return append([]deviceApp(nil), pairedDevice.apps...)
}

func cachedDeviceHasPackage(pkg string) bool {
	pairedDevice.RLock()
	defer pairedDevice.RUnlock()
	for _, app := range pairedDevice.apps {
		if app.Package == pkg {
			return true
		}
	}
	return false
}

func cachedDeviceAppName(pkg string) string {
	for _, app := range snapshotDeviceApps() {
		if app.Package == pkg {
			return app.Name
		}
	}
	return ""
}

func iconDataURI(icon string) string {
	icon = strings.TrimSpace(icon)
	switch {
	case icon == "":
		return ""
	case strings.HasPrefix(icon, "data:image/"):
		return icon
	case strings.HasPrefix(icon, "UklGR"): // RIFF/WEBP
		return "data:image/webp;base64," + icon
	case strings.HasPrefix(icon, "iVBOR"): // PNG
		return "data:image/png;base64," + icon
	case strings.HasPrefix(icon, "/9j/"): // JPEG
		return "data:image/jpeg;base64," + icon
	case strings.HasPrefix(icon, "PHN2Zy"), strings.HasPrefix(icon, "PD94"): // SVG
		return "data:image/svg+xml;base64," + icon
	default:
		return "data:image/png;base64," + icon
	}
}

func appManagerJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

// appManagerGuard enforces method, local-only access and, for POST, a JSON
// content type and a same-origin check. It writes the error response itself.
func appManagerGuard(w http.ResponseWriter, r *http.Request, method string) bool {
	if r.Method != method {
		w.Header().Set("Allow", method)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return false
	}
	if !isLocalRequest(r) {
		http.Error(w, "local access only", http.StatusForbidden)
		return false
	}
	if method == http.MethodPost {
		mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || mediaType != "application/json" {
			http.Error(w, "Content-Type must be application/json", http.StatusUnsupportedMediaType)
			return false
		}
		if origin := r.Header.Get("Origin"); origin != "" {
			parsed, err := url.Parse(origin)
			if err != nil || parsed.Host != r.Host {
				http.Error(w, "cross-origin request rejected", http.StatusForbidden)
				return false
			}
		}
	}
	return true
}

// GET /api/device-apps-view
func deviceAppsViewHandler(w http.ResponseWriter, r *http.Request) {
	if !appManagerGuard(w, r, http.MethodGet) {
		return
	}
	apps := snapshotDeviceApps()
	views := make([]deviceAppView, 0, len(apps))
	for _, app := range apps {
		views = append(views, deviceAppView{
			Name:    app.Name,
			Package: app.Package,
			IconSrc: iconDataURI(app.Icon),
		})
	}
	appManagerJSON(w, http.StatusOK, views)
}

// GET /api/scrcpy-status
func scrcpyStatusHandler(w http.ResponseWriter, r *http.Request) {
	if !appManagerGuard(w, r, http.MethodGet) {
		return
	}
	device, paired := activeDevice()
	appManagerJSON(w, http.StatusOK, map[string]any{
		"paired":    paired,
		"device_ip": device.IP,
		"active":    activeScrcpyCount(),
	})
}

// POST /apps-manager/launch
func deviceAppLaunchHandler(w http.ResponseWriter, r *http.Request) {
	if !appManagerGuard(w, r, http.MethodPost) {
		return
	}
	var req struct {
		Package   string `json:"package"`
		Portrait  bool   `json:"portrait"`
		ScreenOff bool   `json:"screen_off"`
		NoAudio   bool   `json:"no_audio"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		writeCastError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if req.Package != "" && (!androidPackageName.MatchString(req.Package) || !cachedDeviceHasPackage(req.Package)) {
		writeCastError(w, http.StatusBadRequest, "unknown_package", "package is not in the paired device's app list")
		return
	}
	device, paired := activeDevice()
	if !paired {
		writeCastError(w, http.StatusConflict, "not_paired", "no app device is paired")
		return
	}
	ip := net.ParseIP(device.IP)
	if ip == nil || ip.To4() == nil {
		writeCastError(w, http.StatusBadRequest, "ipv4_required", "the paired device must use an IPv4 address")
		return
	}
	target := req.Package
	if target == "" {
		target = "entire screen"
	}
	opts := scrcpyLaunchOptions{
		Package:   req.Package,
		ScreenOff: req.ScreenOff,
		Portrait:  req.Portrait,
		NoAudio:   req.NoAudio,
	}
	if err := startScrcpyWithOptions(ip.To4().String(), opts); err != nil {
		appLogf("apps manager: could not launch %s: %v", target, err)
		writeCastError(w, http.StatusServiceUnavailable, "scrcpy_start_failed", err.Error())
		return
	}
	appLogf("apps manager: launched %s (portrait=%t, screen_off=%t, no_audio=%t)", target, req.Portrait, req.ScreenOff, req.NoAudio)
	appManagerJSON(w, http.StatusAccepted, map[string]string{"status": "started"})
}

// POST /apps-manager/stop
func deviceAppStopHandler(w http.ResponseWriter, r *http.Request) {
	if !appManagerGuard(w, r, http.MethodPost) {
		return
	}
	stopped, err := stopAllScrcpy()
	if err != nil {
		appLogf("apps manager: stop failed: %v", err)
		writeCastError(w, http.StatusInternalServerError, "stop_failed", err.Error())
		return
	}
	appLogf("apps manager: stop signal sent to %d scrcpy session(s)", stopped)
	appManagerJSON(w, http.StatusOK, map[string]any{"success": true, "stopped": stopped})
}

// POST /apps-manager/refresh-apps
func deviceAppRefreshHandler(w http.ResponseWriter, r *http.Request) {
	if !appManagerGuard(w, r, http.MethodPost) {
		return
	}
	count, err := refreshPairedDeviceApps()
	if err != nil {
		appLogf("apps manager: device app refresh failed: %v", err)
		writeCastError(w, http.StatusBadGateway, "app_refresh_failed", err.Error())
		return
	}
	appManagerJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"count":   count,
		"message": fmt.Sprintf("Loaded %d apps from the paired device", count),
	})
}

// POST /apps-manager/exit
func deviceAppExitHandler(w http.ResponseWriter, r *http.Request) {
	if !appManagerGuard(w, r, http.MethodPost) {
		return
	}
	if err := shutdownCrossBoardHTTPServer(); err != nil {
		writeCastError(w, http.StatusInternalServerError, "shutdown_failed", err.Error())
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// GET /apps-manager
func deviceAppManagerPage(w http.ResponseWriter, r *http.Request) {
	if !appManagerGuard(w, r, http.MethodGet) {
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
	page := strings.ReplaceAll(deviceAppManagerHTML, "{{ICON_VERSION}}", appIconVersion())
	_, _ = w.Write([]byte(page))
}

// POST /apps-manager/open
func deviceAppManagerOpenHandler(w http.ResponseWriter, r *http.Request) {
	if !appManagerGuard(w, r, http.MethodPost) {
		return
	}
	if err := openDeviceAppManagerWindow(); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func openDeviceAppManagerWindow() error {
	pageURL := fmt.Sprintf("http://127.0.0.1:%d/apps-manager", serverListenPort)

	for _, candidate := range browserCandidates() {
		path := candidate
		if filepath.IsAbs(candidate) {
			if _, err := os.Stat(candidate); err != nil {
				continue
			}
		} else {
			found, err := exec.LookPath(candidate)
			if err != nil {
				continue
			}
			path = found
		}
		args := []string{"--app=" + pageURL, "--window-size=920,760"}
		if configDir, err := os.UserConfigDir(); err == nil {
			args = append(args, "--user-data-dir="+filepath.Join(configDir, "CrossBoard", "cast-browser"))
		}
		if runtime.GOOS == "linux" {
			args = append(args, "--class=CrossBoard", "--name=CrossBoard")
		}
		cmd := exec.Command(path, args...)
		if err := cmd.Start(); err == nil {
			go func() { _ = cmd.Wait() }()
			return nil
		}
	}

	return fmt.Errorf("no supported Chromium-based browser was found; install Chrome, Edge, Chromium, or Brave to open the CrossBoard app window")
}

func browserCandidates() []string {
	switch runtime.GOOS {
	case "windows":
		var out []string
		for _, base := range []string{os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramFiles"), os.Getenv("LocalAppData")} {
			if base == "" {
				continue
			}
			out = append(out,
				filepath.Join(base, `Microsoft\Edge\Application\msedge.exe`),
				filepath.Join(base, `Google\Chrome\Application\chrome.exe`),
				filepath.Join(base, `BraveSoftware\Brave-Browser\Application\brave.exe`),
			)
		}
		return out
	case "darwin":
		paths := []string{
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
			"/Applications/Brave Browser.app/Contents/MacOS/Brave Browser",
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
		}
		if home, err := os.UserHomeDir(); err == nil {
			paths = append(paths,
				filepath.Join(home, "Applications/Google Chrome.app/Contents/MacOS/Google Chrome"),
				filepath.Join(home, "Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge"),
				filepath.Join(home, "Applications/Brave Browser.app/Contents/MacOS/Brave Browser"),
				filepath.Join(home, "Applications/Chromium.app/Contents/MacOS/Chromium"),
			)
		}
		return paths
	default:
		return []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "microsoft-edge", "brave-browser"}
	}
}

const deviceAppManagerHTML = `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<title>CrossBoard</title>
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="application-name" content="CrossBoard">
<link rel="icon" href="/crossboard_icon.png?v={{ICON_VERSION}}" type="image/png" sizes="256x256">
<link rel="icon" href="/crossboard_icon.ico?v={{ICON_VERSION}}" type="image/x-icon" sizes="any">
<style>
:root{color-scheme:light dark;--bg1:#e6ecf6;--bg2:#c9d3e4;--panel:rgba(255,255,255,.82);--solid:#ffffff;--text:#1c2130;--muted:#677088;--line:rgba(28,33,48,.12);--accent:#2f6bff;--danger:#e5484d;--hover:rgba(47,107,255,.10);--field:rgba(255,255,255,.95);--chip:rgba(28,33,48,.07);--edge:#1c2130;--shadow:0 12px 40px rgba(28,33,48,.2)}
@media (prefers-color-scheme:dark){:root{--bg1:#1a1e2a;--bg2:#10131b;--panel:rgba(34,39,52,.86);--solid:#222736;--text:#eceff6;--muted:#9aa2b8;--line:rgba(255,255,255,.10);--accent:#5f8cff;--hover:rgba(95,140,255,.16);--field:rgba(20,23,31,.92);--chip:rgba(255,255,255,.08);--edge:#05070b;--shadow:0 12px 40px rgba(0,0,0,.55)}}
*{box-sizing:border-box}
[hidden]{display:none!important}
html,body{margin:0;min-height:100%}
body{font:14px "Segoe UI",system-ui,sans-serif;color:var(--text);background:linear-gradient(135deg,var(--bg1),var(--bg2)) fixed}
.hero{display:flex;align-items:center;justify-content:space-between;gap:24px;padding:32px 48px 0;min-height:320px;overflow:hidden}
.hero-text{max-width:460px;padding-bottom:36px}
h1{margin:0 0 6px;font-size:26px;font-weight:600}
.sub{margin:0 0 20px;color:var(--muted)}
.actions{display:flex;gap:10px;margin-bottom:14px}
.btn{font:inherit;padding:9px 20px;border-radius:999px;border:1px solid var(--line);background:var(--field);color:var(--text);cursor:pointer}
.btn:hover:not(:disabled){filter:brightness(.97)}
.btn:disabled{opacity:.45;cursor:default}
.btn.primary{background:var(--accent);color:#fff;border-color:transparent}
.btn.danger{color:var(--danger);border-color:var(--danger);background:transparent}
.chips{display:flex;flex-wrap:wrap;gap:8px}
.chips.col{flex-direction:column;align-items:stretch}
.chip{display:inline-flex;align-items:center;gap:8px;padding:8px 14px;border-radius:999px;border:1px solid var(--line);background:var(--field);color:var(--text);font:inherit;cursor:pointer;user-select:none;transition:background .15s,border-color .15s,color .15s}
.chip svg{width:16px;height:16px;flex:none;stroke:currentColor;fill:none;stroke-width:2;stroke-linecap:round;stroke-linejoin:round}
.chip:hover{border-color:var(--accent)}
.chip:focus-visible{outline:2px solid var(--accent);outline-offset:2px}
.chip[aria-checked="true"]{background:var(--accent);border-color:transparent;color:#fff}
.phone{flex:none;align-self:flex-end;margin-bottom:-70px;margin-right:40px;width:200px;height:360px;border-radius:36px;border:8px solid var(--edge);background:linear-gradient(160deg,#cfe0ff,#e6d8ff 60%,#fdfdff);position:relative;box-shadow:var(--shadow);display:flex;align-items:center;justify-content:center}
.phone::before{content:"";position:absolute;top:10px;left:50%;transform:translateX(-50%);width:56px;height:6px;border-radius:4px;background:var(--edge)}
.phone .cast{width:64px;height:64px;border-radius:18px;background:#fff;display:flex;align-items:center;justify-content:center;box-shadow:0 4px 16px rgba(47,107,255,.25)}
.phone .cast svg{width:34px;height:34px;stroke:var(--accent)}
.phone .badge{position:absolute;bottom:92px;font-size:11px;padding:3px 10px;border-radius:999px;background:rgba(28,33,48,.55);color:#fff}
.phone.live .badge{background:#1f9d55}
.phone.live{animation:pulse 2s ease-in-out infinite}
@keyframes pulse{50%{box-shadow:0 12px 40px rgba(31,157,85,.55)}}
.apps{margin:0 24px 24px;padding:16px 20px 12px;background:var(--panel);backdrop-filter:blur(14px);border:1px solid var(--line);border-radius:18px;box-shadow:var(--shadow);position:relative}
.apps-head{display:flex;align-items:center;justify-content:space-between;gap:16px;margin-bottom:12px}
h2{margin:0;font-size:15px;font-weight:600}
h2 span{color:var(--muted);font-weight:400}
#search{width:240px;padding:8px 14px;border-radius:999px;border:1px solid var(--line);background:var(--field);color:var(--text);font:inherit;outline:none}
#search:focus{border-color:var(--accent)}
.grid{display:grid;grid-template-columns:repeat(auto-fill,minmax(92px,1fr));gap:10px 6px}
.tile{display:flex;flex-direction:column;align-items:center;gap:8px;padding:10px 4px;border:0;border-radius:12px;background:none;color:var(--text);font:inherit;cursor:pointer;min-width:0}
.tile:hover,.tile:focus-visible{background:var(--hover);outline:none}
.icon{width:52px;height:52px;border-radius:14px;object-fit:contain;background:var(--chip);flex:none}
.fallback{display:flex;align-items:center;justify-content:center;font-weight:600;font-size:20px;color:var(--accent)}
.label{font-size:12px;max-width:100%;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.empty{grid-column:1/-1;text-align:center;color:var(--muted);padding:36px 0}
.more{display:block;margin:8px auto 0;padding:6px 16px;border:0;background:none;color:var(--muted);font:inherit;cursor:pointer}
.more:hover{color:var(--text)}
dialog{border:1px solid var(--line);border-radius:18px;padding:0;background:var(--solid);color:var(--text);width:340px;box-shadow:var(--shadow)}
dialog::backdrop{background:rgba(0,0,0,.4)}
.wrap{padding:20px}
.dlg-head{display:flex;align-items:center;gap:14px;margin-bottom:18px}
.dlg-name{font-size:16px;font-weight:600}
.pkg{font-size:12px;color:var(--muted);word-break:break-all}
.caption{font-size:12px;color:var(--muted);margin-bottom:6px}
.seg{display:flex;background:var(--chip);border-radius:999px;padding:3px;margin-bottom:14px}
.seg button{flex:1;border:0;background:none;color:var(--text);padding:8px;border-radius:999px;font:inherit;cursor:pointer}
.seg button.on{background:var(--accent);color:#fff;font-weight:600}
.dlg-actions{display:flex;justify-content:flex-end;gap:10px;margin-top:18px}
#toast{position:fixed;left:50%;bottom:22px;transform:translate(-50%,20px);max-width:80%;padding:10px 18px;border-radius:12px;background:#1c2130;color:#fff;opacity:0;pointer-events:none;transition:opacity .2s,transform .2s}
#toast.show{opacity:1;transform:translate(-50%,0)}
#toast.error{background:#b3262b}
</style>
</head>
<body>
<section class="hero">
  <div class="hero-text">
    <h1>Cast phone screen</h1>
    <p class="sub" id="deviceLine">Checking device...</p>
    <div class="actions">
      <button class="btn primary" id="castBtn" disabled>Cast screen</button>
      <button class="btn danger" id="stopBtn" disabled>Stop all</button>
      <button class="btn" id="exitBtn" type="button">Exit CrossBoard</button>
    </div>
    <div class="chips">
      <button type="button" class="chip" id="heroScreenOff" role="switch" aria-checked="false">
        <svg viewBox="0 0 24 24"><path d="M12 2v10"/><path d="M18.4 6.6a9 9 0 1 1-12.8 0"/></svg>Phone screen off
      </button>
      <button type="button" class="chip" id="heroNoAudio" role="switch" aria-checked="false">
        <svg viewBox="0 0 24 24"><polygon points="11 5 6 9 2 9 2 15 6 15 11 19 11 5"/><line x1="23" y1="9" x2="17" y2="15"/><line x1="17" y1="9" x2="23" y2="15"/></svg>Mute audio
      </button>
    </div>
  </div>
  <div class="phone" id="phone">
    <div class="cast"><svg viewBox="0 0 24 24" fill="none" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M3 8V6a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2h-6"/><path d="M3 12a9 9 0 0 1 9 9"/><path d="M3 16a5 5 0 0 1 5 5"/><circle cx="3.5" cy="20.5" r=".8"/></svg></div>
    <div class="badge" id="badge">Not paired</div>
  </div>
</section>

<section class="apps">
  <div class="apps-head">
      <div><h2>Cast phone apps <span id="count"></span></h2><button class="more" id="refreshApps" type="button">Refresh from phone</button></div>
    <input id="search" type="search" placeholder="Search apps">
  </div>
  <div class="grid" id="grid"></div>
  <button class="more" id="more" hidden>More apps</button>
</section>

<dialog id="dlg">
  <div class="wrap">
    <div class="dlg-head">
      <img class="icon" id="dlgIcon" alt="">
      <div>
        <div class="dlg-name" id="dlgName"></div>
        <div class="pkg" id="dlgPkg"></div>
      </div>
    </div>
    <div class="caption">Orientation</div>
    <div class="seg" id="orient">
      <button type="button" data-v="portrait">Portrait</button>
      <button type="button" data-v="landscape">Landscape</button>
    </div>
    <div class="chips col">
      <button type="button" class="chip" id="optNoAudio" role="switch" aria-checked="false">
        <svg viewBox="0 0 24 24"><polygon points="11 5 6 9 2 9 2 15 6 15 11 19 11 5"/><line x1="23" y1="9" x2="17" y2="15"/><line x1="17" y1="9" x2="23" y2="15"/></svg>Mute audio in window
      </button>
      <button type="button" class="chip" id="optScreenOff" role="switch" aria-checked="false">
        <svg viewBox="0 0 24 24"><path d="M12 2v10"/><path d="M18.4 6.6a9 9 0 1 1-12.8 0"/></svg>Turn phone screen off
      </button>
    </div>
    <div class="dlg-actions">
      <button class="btn" id="dlgCancel" type="button">Cancel</button>
      <button class="btn primary" id="dlgLaunch" type="button">Launch</button>
    </div>
  </div>
</dialog>
<div id="toast" role="status"></div>

<script>
(function () {
  "use strict";
  const $ = (id) => document.getElementById(id);
  const PREVIEW_ROWS = 3, MIN_TILE = 92, GAP_X = 6;
  const grid = $("grid"), search = $("search"), more = $("more"), dlg = $("dlg");
  let apps = [], lastRaw = "", expanded = false, selected = null, launching = false, message = "";
  let status = { paired: false, device_ip: "", active: 0 };
  let prefs = loadPrefs();
  let counts = loadCounts();

  function loadPrefs() {
    const base = { portrait: true, noAudio: false, screenOff: false };
    try { return Object.assign(base, JSON.parse(localStorage.getItem("cb_launch_prefs") || "{}")); }
    catch (e) { return base; }
  }
  function savePrefs() {
    try { localStorage.setItem("cb_launch_prefs", JSON.stringify(prefs)); } catch (e) {}
  }
  function loadCounts() {
    try { return JSON.parse(localStorage.getItem("cb_launch_counts") || "{}") || {}; }
    catch (e) { return {}; }
  }
  function bumpCount(pkg) {
    if (!pkg) return;
    counts[pkg] = (counts[pkg] || 0) + 1;
    try { localStorage.setItem("cb_launch_counts", JSON.stringify(counts)); } catch (e) {}
  }
  function byFrequency(a, b) {
    return (counts[b.package] || 0) - (counts[a.package] || 0) || a.name.localeCompare(b.name);
  }

  function setChip(el, on) { el.setAttribute("aria-checked", on ? "true" : "false"); }
  function chipOn(el) { return el.getAttribute("aria-checked") === "true"; }
  function bindChip(el, onChange) {
    el.onclick = () => {
      const value = !chipOn(el);
      setChip(el, value);
      if (onChange) onChange(value);
    };
  }

  let toastTimer;
  function toast(text, isError) {
    const t = $("toast");
    t.textContent = text;
    t.className = "show" + (isError ? " error" : "");
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => { t.className = ""; }, isError ? 6000 : 3000);
  }

  async function post(url, body) {
    const res = await fetch(url, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body || {})
    });
    const text = await res.text();
    let data = {};
    try { data = JSON.parse(text); } catch (e) { data = { message: text }; }
    if (!res.ok) throw new Error(data.message || data.error || ("HTTP " + res.status));
    return data;
  }

  function fallbackIcon(name, cls) {
    const d = document.createElement("div");
    d.className = cls + " fallback";
    d.textContent = ((name || "?")[0] || "?").toUpperCase();
    return d;
  }

  function makeIcon(app) {
    if (!app.icon_src) return fallbackIcon(app.name, "icon");
    const img = document.createElement("img");
    img.className = "icon";
    img.alt = "";
    img.loading = "lazy";
    img.src = app.icon_src;
    img.onerror = () => img.replaceWith(fallbackIcon(app.name, "icon"));
    return img;
  }

  function emptyNode(text) {
    const d = document.createElement("div");
    d.className = "empty";
    d.textContent = text;
    return d;
  }

  function previewCount() {
    const columns = Math.max(1, Math.floor((grid.clientWidth + GAP_X) / (MIN_TILE + GAP_X)));
    return columns * PREVIEW_ROWS;
  }

  function render() {
    const q = search.value.trim().toLowerCase();
    grid.replaceChildren();
    if (message) {
      grid.appendChild(emptyNode(message));
      more.hidden = true;
      $("count").textContent = "";
      return;
    }
    const matches = apps
      .filter((a) => !q || a.name.toLowerCase().includes(q) || a.package.toLowerCase().includes(q))
      .sort(byFrequency);
    $("count").textContent = apps.length ? "(" + (q ? matches.length + " of " + apps.length : apps.length) + ")" : "";
    if (!matches.length) {
      grid.appendChild(emptyNode(apps.length ? "No matching apps." : "No apps received yet. Pair the app device to see its apps here."));
      more.hidden = true;
      return;
    }
    const preview = previewCount();
    const showAll = expanded || q !== "";
    const shown = showAll ? matches : matches.slice(0, preview);
    for (const app of shown) {
      const tile = document.createElement("button");
      tile.type = "button";
      tile.className = "tile";
      tile.title = app.package;
      const label = document.createElement("div");
      label.className = "label";
      label.textContent = app.name;
      tile.append(makeIcon(app), label);
      tile.onclick = () => openDialog(app);
      grid.appendChild(tile);
    }
    more.hidden = q !== "" || matches.length <= preview;
    more.textContent = expanded ? "Fewer apps" : "More apps (" + (matches.length - preview) + ")";
  }

  function setOrient(portrait) {
    for (const b of $("orient").children) b.classList.toggle("on", (b.dataset.v === "portrait") === portrait);
  }
  for (const b of $("orient").children) {
    b.onclick = () => setOrient(b.dataset.v === "portrait");
  }

  function openDialog(app) {
    if (launching) return;
    selected = app;
    $("dlgName").textContent = app.name;
    $("dlgPkg").textContent = app.package;
    const img = $("dlgIcon");
    if (app.icon_src) { img.src = app.icon_src; img.style.visibility = "visible"; }
    else { img.removeAttribute("src"); img.style.visibility = "hidden"; }
    setOrient(prefs.portrait);
    setChip($("optNoAudio"), prefs.noAudio);
    setChip($("optScreenOff"), prefs.screenOff);
    dlg.showModal();
  }
  $("dlgCancel").onclick = () => dlg.close();
  dlg.addEventListener("click", (e) => { if (e.target === dlg) dlg.close(); });
  bindChip($("optNoAudio"));
  bindChip($("optScreenOff"));
  $("dlgLaunch").onclick = () => {
    if (!selected) return;
    prefs.portrait = $("orient").querySelector(".on").dataset.v === "portrait";
    prefs.noAudio = chipOn($("optNoAudio"));
    prefs.screenOff = chipOn($("optScreenOff"));
    savePrefs();
    syncHeroToggles();
    dlg.close();
    launch(selected.package, selected.name);
  };

  function syncHeroToggles() {
    setChip($("heroNoAudio"), prefs.noAudio);
    setChip($("heroScreenOff"), prefs.screenOff);
  }
  bindChip($("heroNoAudio"), (v) => { prefs.noAudio = v; savePrefs(); });
  bindChip($("heroScreenOff"), (v) => { prefs.screenOff = v; savePrefs(); });

  async function launch(pkg, label) {
    if (launching) return;
    launching = true;
    $("castBtn").disabled = true;
    toast("Launching " + label + "...");
    try {
      await post("/apps-manager/launch", {
        package: pkg,
        portrait: prefs.portrait,
        screen_off: prefs.screenOff,
        no_audio: prefs.noAudio
      });
      bumpCount(pkg);
      render();
      toast(label + " launched");
    } catch (e) {
      toast(e.message, true);
    } finally {
      launching = false;
      refreshStatus();
    }
  }

  $("castBtn").onclick = () => launch("", "phone screen");
  $("refreshApps").onclick = async () => {
    const button = $("refreshApps");
    button.disabled = true;
    button.textContent = "Refreshing…";
    try {
      const result = await post("/apps-manager/refresh-apps");
      await refreshApps();
      toast(result.message || "App list refreshed");
    } catch (e) {
      toast(e.message, true);
    } finally {
      button.disabled = false;
      button.textContent = "Refresh from phone";
    }
  };
  $("stopBtn").onclick = async () => {
    try {
      await post("/apps-manager/stop");
      toast("Stop signal sent");
    } catch (e) {
      toast(e.message, true);
    }
    setTimeout(refreshStatus, 800);
  };
  $("exitBtn").onclick = async () => {
    if (!window.confirm("Exit CrossBoard and stop its server?")) return;
    try {
      await post("/apps-manager/exit");
      document.body.textContent = "CrossBoard has stopped. You can close this window.";
    } catch (e) {
      toast(e.message, true);
    }
  };
  more.onclick = () => { expanded = !expanded; render(); };
  search.addEventListener("input", render);

  let resizeTimer;
  window.addEventListener("resize", () => {
    clearTimeout(resizeTimer);
    resizeTimer = setTimeout(render, 150);
  });

  function renderStatus() {
    $("deviceLine").textContent = status.paired
      ? "Control your phone (" + status.device_ip + ") from your PC"
      : "No app device is paired. Press p in the CrossBoard dashboard to pair.";
    $("castBtn").disabled = !status.paired || launching;
    $("stopBtn").disabled = status.active === 0;
    $("stopBtn").textContent = status.active > 0 ? "Stop all (" + status.active + ")" : "Stop all";
    $("phone").classList.toggle("live", status.active > 0);
    $("badge").textContent = status.active > 0 ? "Casting" : (status.paired ? "Connected" : "Not paired");
  }

  async function refreshStatus() {
    try {
      const res = await fetch("/api/scrcpy-status", { cache: "no-store" });
      if (!res.ok) return;
      status = await res.json();
      renderStatus();
    } catch (e) {}
  }

  async function refreshApps() {
    try {
      const res = await fetch("/api/device-apps-view", { cache: "no-store" });
      if (!res.ok) {
        lastRaw = "";
        message = "Server returned " + res.status;
        render();
        return;
      }
      const raw = await res.text();
      if (raw === lastRaw && !message) return;
      apps = JSON.parse(raw);
      message = "";
      lastRaw = raw;
      render();
    } catch (e) {
      lastRaw = "";
      message = "Could not reach CrossBoard: " + e;
      render();
    }
  }

  syncHeroToggles();
  renderStatus();
  refreshApps();
  refreshStatus();
  setInterval(refreshApps, 3000);
  setInterval(refreshStatus, 2000);
})();
</script>
</body>
</html>`

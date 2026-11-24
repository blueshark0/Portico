package application

import (
	"html/template"
	"net/http"
	"time"
)

// ---- 浏览器回调 ----

// CallbackHandler 授权服务器重定向回来的入口。
//
// 该路由无法携带 relay 的入站凭证（它由浏览器跳转触发），因此防护完全依赖
// 一次性的随机 state：未知或已用过的 state 一律拒绝，并且页面内容固定，
// 不回显任何查询参数。
func (m *OAuthManager) CallbackHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		query := r.URL.Query()
		flow := m.takeFlow(query.Get("state"))
		if flow == nil {
			writeCallbackPage(w, http.StatusBadRequest, callbackPage{
				Title:  "授权请求不存在或已过期",
				Detail: "Authorization request not found or expired. 请回到 Portico 重新发起授权。",
			})
			return
		}
		flow.result <- callbackResult{
			code:    query.Get("code"),
			state:   query.Get("state"),
			iss:     query.Get("iss"),
			errCode: query.Get("error"),
			errDesc: query.Get("error_description"),
		}

		wait := time.NewTimer(oauthCallbackWait)
		defer wait.Stop()
		select {
		case <-flow.done:
			if flow.err != nil {
				writeCallbackPage(w, http.StatusBadRequest, callbackPage{
					Title:  "授权失败",
					Detail: "Authorization failed. " + describeAuthorizeError(flow.err).Error(),
				})
				return
			}
			writeCallbackPage(w, http.StatusOK, callbackPage{
				OK:     true,
				Title:  "授权成功",
				Detail: "Authorization complete. 可以关闭此页面并回到 Portico。",
			})
		case <-wait.C:
			writeCallbackPage(w, http.StatusOK, callbackPage{
				OK:     true,
				Title:  "已收到授权结果",
				Detail: "Authorization received. 请回到 Portico 查看连接状态。",
			})
		case <-r.Context().Done():
		}
	})
}

// takeFlow 取出并注销 state 对应的授权：每个 state 只能被回调使用一次。
func (m *OAuthManager) takeFlow(state string) *oauthFlow {
	if state == "" {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	flow := m.flows[state]
	delete(m.flows, state)
	return flow
}

type callbackPage struct {
	OK     bool
	Title  string
	Detail string
}

var callbackPageTemplate = template.Must(template.New("oauth-callback").Parse(`<!doctype html>
<html lang="zh">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Portico</title>
<style>
body{margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;font-family:system-ui,sans-serif;background:#f6f7f9;color:#1f2937}
main{max-width:28rem;padding:2rem;text-align:center}
h1{font-size:1.25rem;margin:0 0 .75rem}
p{margin:0;line-height:1.6;color:#4b5563;word-break:break-word}
.ok h1{color:#047857}.fail h1{color:#b91c1c}
@media (prefers-color-scheme:dark){body{background:#111827;color:#f3f4f6}p{color:#d1d5db}.ok h1{color:#34d399}.fail h1{color:#f87171}}
</style>
</head>
<body>
<main class="{{if .OK}}ok{{else}}fail{{end}}">
<h1>{{.Title}}</h1>
<p>{{.Detail}}</p>
</main>
</body>
</html>
`))

func writeCallbackPage(w http.ResponseWriter, status int, page callbackPage) {
	header := w.Header()
	header.Set("Content-Type", "text/html; charset=utf-8")
	header.Set("Cache-Control", "no-store")
	header.Set("Referrer-Policy", "no-referrer")
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
	w.WriteHeader(status)
	_ = callbackPageTemplate.Execute(w, page)
}

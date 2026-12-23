package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"provider-balance/internal/balance"
)

type managementRequest struct {
	Method  string
	Path    string
	Headers http.Header
	Body    []byte
	Request *managementRequest `json:"request,omitempty"`
}

type managementResponse struct {
	StatusCode int
	Headers    http.Header
	Body       []byte
}

type route struct {
	Method      string `json:",omitempty"`
	Path        string
	Menu        string `json:",omitempty"`
	Description string `json:",omitempty"`
}

var methods = map[string]string{
	"providers": "GET", "balances": "GET", "sync": "POST", "test": "POST",
	"refresh": "POST", "refresh-one": "POST", "settings": "POST", "provider": "POST",
	"alert-settings": "GET", "notifications": "POST", "email": "POST", "test-email": "POST",
}

func registration() (any, error) {
	resources, err := resourceRoutes()
	if err != nil {
		return nil, err
	}
	routes := make([]route, 0, len(methods))
	for name, method := range methods {
		routes = append(routes, route{Method: method, Path: "/plugins/" + pluginID + "/" + name})
	}
	return map[string][]route{"routes": routes, "resources": resources}, nil
}

func jsonResponse(status int, value any) managementResponse {
	body, err := json.Marshal(value)
	if err != nil {
		body = []byte(`{"message":"响应编码失败"}`)
		status = 500
	}
	return managementResponse{StatusCode: status, Body: body, Headers: http.Header{
		"Content-Type":  {"application/json; charset=utf-8"},
		"Cache-Control": {"no-store"}, "X-Content-Type-Options": {"nosniff"},
	}}
}

func problem(status int, message string) managementResponse {
	return jsonResponse(status, map[string]string{"message": message})
}

func decode(raw []byte, dst any) bool {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	return decoder.Decode(dst) == nil && decoder.Decode(new(any)) == io.EOF
}

func headerValue(headers http.Header, key string) string {
	for name, values := range headers {
		if strings.EqualFold(name, key) && len(values) == 1 {
			return strings.TrimSpace(values[0])
		}
	}
	return ""
}

func managementKey(headers http.Header) string {
	if token := headerValue(headers, "X-Management-Key"); token != "" {
		return token
	}
	auth := strings.Fields(headerValue(headers, "Authorization"))
	if len(auth) == 2 && strings.EqualFold(auth[0], "Bearer") {
		return auth[1]
	}
	return ""
}

func handle(req managementRequest) managementResponse {
	if req.Method == http.MethodGet && strings.HasPrefix(req.Path, resourcePrefix) {
		return resource(strings.TrimPrefix(req.Path, resourcePrefix))
	}
	name, ok := strings.CutPrefix(req.Path, apiPrefix)
	if !ok || methods[name] == "" || methods[name] != req.Method {
		return problem(404, "插件路由不存在")
	}
	if len(req.Body) > 64<<10 {
		return problem(413, "配置内容超过大小限制")
	}
	runtimeState.Lock()
	svc := runtimeState.service
	runtimeState.Unlock()
	if svc == nil {
		return problem(503, "插件尚未启动")
	}
	ctx := context.Background()
	var err error
	switch name {
	case "providers", "balances":
		return jsonResponse(200, svc.Snapshot())
	case "sync":
		err = svc.Sync(ctx, managementKey(req.Headers))
		if err == nil || errors.Is(err, balance.ErrCooldown) && svc.Snapshot().SyncedAt != nil {
			return jsonResponse(200, svc.Snapshot())
		}
		return problem(502, err.Error())
	case "refresh":
		var count int
		count, err = svc.RefreshAll()
		if err == nil {
			return jsonResponse(202, map[string]int{"queued": count})
		}
	case "refresh-one":
		var body struct {
			ID string `json:"id"`
		}
		if !decode(req.Body, &body) || body.ID == "" {
			return problem(400, "请指定供应商")
		}
		err = svc.RefreshOne(body.ID)
		if err == nil {
			return jsonResponse(202, map[string]int{"queued": 1})
		}
	case "test", "provider":
		var body struct {
			ID     string                 `json:"id"`
			Config *balance.ProviderInput `json:"config"`
		}
		if !decode(req.Body, &body) || body.ID == "" || body.Config == nil {
			return problem(400, "供应商查询设置格式错误")
		}
		if name == "provider" {
			err = svc.Validate(body.ID, *body.Config)
			if err == nil {
				// 由面板向 v8 写入单个节点，避免在管理回调内同步等待自身重载。
				return jsonResponse(200, body.Config.ProviderConfig)
			}
		} else {
			var result *balance.Result
			result, err = svc.Test(ctx, body.ID, *body.Config)
			if err == nil {
				return jsonResponse(200, result)
			}
		}
	case "alert-settings":
		return jsonResponse(200, svc.AlertSettings())
	case "notifications":
		// 兼容旧面板提交的币种，校验响应只返回当前支持的字段。
		var input struct {
			balance.NotificationSettings
			LegacyCurrency string `json:"currency"`
		}
		if !decode(req.Body, &input) {
			return problem(400, "通知设置格式错误")
		}
		settings := input.NotificationSettings
		err = svc.ValidateAlert(settings)
		if err == nil {
			return jsonResponse(200, settings)
		}
	case "email", "test-email":
		var input balance.EmailInput
		if !decode(req.Body, &input) {
			return problem(400, "邮箱设置格式错误")
		}
		if name == "test-email" {
			err = svc.TestEmail(ctx, input)
		} else {
			err = svc.ValidateEmail(input)
		}
		if err == nil {
			return jsonResponse(200, map[string]bool{"ok": true})
		}
	case "settings":
		var general balance.General
		if !decode(req.Body, &general) {
			return problem(400, "全局设置格式错误")
		}
		if general.MergeSameBaseURL == nil {
			general.MergeSameBaseURL = svc.Snapshot().General.MergeSameBaseURL
		}
		err = balance.ValidateGeneral(general)
		if err == nil {
			return jsonResponse(200, general)
		}
	}
	if errors.Is(err, balance.ErrBusy) || errors.Is(err, balance.ErrCooldown) {
		return problem(429, err.Error())
	}
	if err == nil {
		return problem(500, "查询未完成")
	}
	return problem(422, err.Error())
}

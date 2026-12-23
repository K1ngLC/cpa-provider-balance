package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"sync"

	brand "provider-balance"
	"provider-balance/internal/balance"
)

const (
	pluginID          = "cpa-provider-balance"
	pluginName        = "供应商余额"
	pluginVersion     = "1.2.1"
	pluginAuthor      = "K1ngLC"
	pluginRepository  = "https://github.com/k1nglc"
	pluginDescription = "集中查看供应商余额和订阅额度，支持 Sub2API、DeepSeek、NewAPI 和自定义查询接口。"
	apiPrefix         = "/v0/management/plugins/" + pluginID + "/"
	resourcePrefix    = "/v0/resource/plugins/" + pluginID + "/"
)

// 管理端可直接显示内嵌图标，无需访问插件资源路由或外部网站。
var pluginLogo = "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(brand.LogoJPEG)

var runtimeState struct {
	sync.Mutex
	service *balance.Service
}

func main() {}

func dispatch(method string, raw []byte) (any, error) {
	switch method {
	case "plugin.register", "plugin.reconfigure":
		var request struct {
			ConfigYAML []byte `json:"config_yaml"`
		}
		if len(raw) > 0 && json.Unmarshal(raw, &request) != nil {
			return nil, errors.New("插件注册参数无效")
		}
		cfg, err := balance.LoadSettings(request.ConfigYAML)
		if err != nil {
			return nil, err
		}
		runtimeState.Lock()
		if runtimeState.service == nil {
			runtimeState.service = balance.NewService(cfg)
		} else {
			runtimeState.service.Reconfigure(cfg)
		}
		runtimeState.Unlock()
		return map[string]any{
			"schema_version": 6,
			"metadata": map[string]any{
				"Name":             pluginName,
				"Version":          pluginVersion,
				"Author":           pluginAuthor,
				"GitHubRepository": pluginRepository,
				"Logo":             pluginLogo,
				"ConfigFields": []any{
					map[string]string{
						"Name":        "management-origin",
						"Type":        "string",
						"Description": "手动填写管理 API 的回环基地址，例如 http://127.0.0.1:18317。留空时使用 CPA_BALANCE_MANAGEMENT_ORIGIN 或默认地址 http://127.0.0.1:8317。",
					},
					map[string]string{
						"Name":        "balance",
						"Type":        "object",
						"Description": pluginDescription + " 请在供应商余额面板中配置。",
					},
				},
			},
			"capabilities": map[string]bool{"management_api": true},
		}, nil
	case "management.register":
		return registration()
	case "management.handle":
		var request managementRequest
		if err := json.Unmarshal(raw, &request); err != nil {
			return nil, errors.New("无法解析 CPA 管理请求")
		}
		if request.Request != nil {
			request = *request.Request
		}
		return handle(request), nil
	case "plugin.quiesce", "plugin.shutdown":
		shutdown()
		return struct{}{}, nil
	default:
		return nil, errors.New("不支持的插件调用")
	}
}

func shutdown() {
	runtimeState.Lock()
	svc := runtimeState.service
	runtimeState.service = nil
	runtimeState.Unlock()
	if svc != nil {
		svc.Close()
	}
}

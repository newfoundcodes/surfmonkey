package api

import (
	"github.com/newfoundcodes/surfmonkey/internal/browser"
)

type sleepParams struct {
	Ms int `json:"ms" doc:"Milliseconds to wait." example:"500"`
}

type cookiesParams struct {
	Cookies []browser.Cookie `json:"cookies" doc:"Cookies to set."`
}

type deleteCookieParams struct {
	Name   string `json:"name" doc:"Cookie name."`
	Domain string `json:"domain,omitempty" doc:"Cookie domain."`
	Path   string `json:"path,omitempty" doc:"Cookie path."`
	URL    string `json:"url,omitempty" doc:"URL to match."`
}

type storageParams struct {
	Area  string            `json:"area,omitempty" doc:"local or session." enum:"local,session"`
	Op    string            `json:"op" doc:"Operation." enum:"list,get,set,remove,clear"`
	Key   string            `json:"key,omitempty" doc:"Key for get/remove."`
	Value string            `json:"value,omitempty" doc:"Value for set with a single key."`
	Items map[string]string `json:"items,omitempty" doc:"Key/value pairs for set."`
}

type assertParams struct {
	Expression string `json:"expression" doc:"JavaScript expression that must be truthy." example:"document.querySelector('#ok') !== null"`
	Message    string `json:"message,omitempty" doc:"Failure message."`
}

type scrollBottomParams struct {
	DelayMs int `json:"delayMs,omitempty" doc:"Delay between scroll steps."`
}

type checkParams struct {
	Selector string `json:"selector" doc:"Checkbox or radio selector."`
	browser.FrameRef
}

type rawParams = browser.RawCommand

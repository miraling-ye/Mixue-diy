package protocol

import (
	"context"
	"fmt"
	"net/http"
	"strings"
)

const (
	LoginPath      = "/v1/app/login"
	LoginAuthPath  = "/v2/app/loginByAuthCode"
	CaptchaSMSPath = "/v1/app/captchaSms"
)

var (
	tokenKeys    = map[string]bool{"accesstoken": true, "access_token": true, "token": true, "authorization": true, "jwt": true, "ssostoken": true, "usertoken": true, "atoken": true, "maccesstoken": true, "mytoken": true}
	cidKeys      = map[string]bool{"x-ssos-cid": true, "xssoscid": true, "cid": true, "ssoscid": true, "subaccountid": true, "accountid": true}
	authCodeKeys = map[string]bool{"authcode": true, "tempcode": true, "tempauthcode": true, "temporarycode": true, "logincode": true}
)

// LoginResult holds the extracted session credentials from SMS login.
type LoginResult struct {
	Token    string
	CID      string
	Code     int
	Message  string
	HTTPCode int
}

// LoginWithSMS exchanges (phone, smsCode) for Access-Token and optional x-ssos-cid.
func (c *Client) LoginWithSMS(ctx context.Context, phone, smsCode, cidHint, appID string) (*LoginResult, error) {
	st, data, raw, hdr, err := c.PostSigned(ctx, LoginPath, map[string]any{
		"mobilePhone": phone,
		"captcha":     smsCode,
	}, nil, 4)
	if err != nil {
		return nil, fmt.Errorf("登录请求失败: %w", err)
	}
	res := &LoginResult{HTTPCode: st}

	if code, ok := TopCode(data); ok && code != 0 {
		msg := strings.TrimSpace(strings.ReplaceAll(fmt.Sprint(data["msg"]), "<br>", " "))
		if msg == "" || msg == "<nil>" {
			msg = fmt.Sprintf("code=%d", code)
		}
		res.Code = code
		res.Message = msg
		return res, fmt.Errorf("%s", msg)
	}

	token := pickHeader(hdr, "Access-Token", "Token")
	if token == "" {
		token = pickFromJSON(data, tokenKeys, 20)
	}
	if token == "" {
		token = pickFromJSON(data, tokenKeys, 8)
	}
	cid := pickHeader(hdr, "x-ssos-cid", "xssos-cid")
	if cid == "" {
		cid = pickFromJSON(data, cidKeys, 1)
	}
	if cid == "" {
		cid = cidHint
	}

	// Two-stage exchange if server only returned authCode.
	if token == "" {
		if authCode := pickFromJSON(data, authCodeKeys, 4); authCode != "" {
			if appID == "" {
				appID = c.Paths.LoadAppContract().AppID
			}
			if appID != "" {
				_, d2, _, hdr2, err2 := c.PostSigned(ctx, LoginAuthPath, map[string]any{
					"appId":    appID,
					"authCode": authCode,
				}, nil, 2)
				if err2 == nil {
					if t2 := pickHeader(hdr2, "Access-Token", "Token"); t2 != "" {
						token = t2
					} else if t2 := pickFromJSON(d2, tokenKeys, 8); t2 != "" {
						token = t2
					}
					if c2 := pickFromJSON(d2, cidKeys, 1); c2 != "" {
						cid = c2
					}
				}
			}
		}
	}

	if token == "" {
		return res, fmt.Errorf("响应里没找到 Access-Token (HTTP %d, %s)", st, truncate(string(raw), 120))
	}

	res.Token = token
	res.CID = cid
	return res, nil
}

func pickHeader(hdr http.Header, names ...string) string {
	if hdr == nil {
		return ""
	}
	for _, n := range names {
		if v := strings.TrimSpace(hdr.Get(n)); v != "" {
			return v
		}
	}
	return ""
}

func pickFromJSON(data any, keys map[string]bool, minLen int) string {
	var found string
	var walk func(any)
	walk = func(node any) {
		if found != "" || node == nil {
			return
		}
		switch x := node.(type) {
		case map[string]any:
			// Check direct preferred keys first
			for k, v := range x {
				if keys[strings.ToLower(k)] {
					if s, ok := v.(string); ok && len(s) >= minLen {
						found = s
						return
					}
				}
			}
			for _, v := range x {
				walk(v)
				if found != "" {
					return
				}
			}
		case []any:
			for _, v := range x {
				walk(v)
				if found != "" {
					return
				}
			}
		}
	}
	walk(data)
	return found
}

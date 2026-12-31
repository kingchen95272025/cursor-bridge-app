package bridgeclient

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// NormalizeBaseURL validates and normalizes a machine address to
// "scheme://host[:port]" without a trailing slash, query or fragment.
//
// allowHTTP controls plain http: the Android app passes false (Release only
// supports HTTPS; loopback debugging is handled by the caller if needed).
// A missing scheme defaults to https, so pasting "tunnel.example.com" works.
func NormalizeBaseURL(raw string, allowHTTP bool) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", errors.New("请输入机器地址")
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return "", errors.New("地址格式无效")
	}
	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "https":
	case "http":
		if !allowHTTP {
			return "", errors.New("仅支持 HTTPS 地址（固定域名 / 快速隧道）")
		}
	default:
		return "", errors.New("地址需以 https:// 开头")
	}
	if u.User != nil {
		return "", errors.New("地址不能包含用户名或密码")
	}
	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return "", errors.New("地址不能包含查询参数或 # 片段")
	}
	if p := u.Path; p != "" && p != "/" {
		return "", errors.New("地址只需填写到主机和端口，不要带路径")
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" {
		return "", errors.New("地址缺少主机名")
	}
	if strings.ContainsAny(host, " \t\r\n/\\") {
		return "", errors.New("地址主机名无效")
	}
	port := u.Port()
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return "", errors.New("端口无效")
		}
		port = strconv.Itoa(n)
	}
	h := host
	if strings.Contains(host, ":") {
		h = "[" + host + "]"
	}
	if port != "" {
		h += ":" + port
	}
	return scheme + "://" + h, nil
}

// OriginOf returns the scheme://host[:port] origin of a normalized base URL.
func OriginOf(baseURL string) string {
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host)
}

// HostNameOf returns the hostname of a base URL (no port, no brackets).
func HostNameOf(baseURL string) string {
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

// IsHTTPS reports whether a base URL uses https.
func IsHTTPS(baseURL string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(baseURL)), "https://")
}

// IsLoopback reports whether a base URL points at the local loopback address.
func IsLoopback(baseURL string) bool {
	switch HostNameOf(baseURL) {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	return false
}

// PageURL is the remote-control page address loaded in the machine WebView:
// the execution service root with ?shell=1 (shell mode: home back returns to
// the host instead of opening the page's own sidebar).
func PageURL(baseURL string) string {
	return strings.TrimRight(strings.TrimSpace(baseURL), "/") + "/?shell=1"
}

// conversationIDPattern mirrors the execution page's CONVERSATION_ID rule.
var conversationIDPattern = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,160}$`)

// ValidConversationID reports whether id is a conversation id the execution
// service and page accept (letters, digits, _ . : - up to 160 chars).
func ValidConversationID(id string) bool { return conversationIDPattern.MatchString(id) }

// PageURLWithConversation is the remote-control page address targeted at one
// conversation: ?shell=1 plus ?conversation=<id>, which the page opens
// directly (the shell back gesture still returns to the list). An invalid id
// falls back to the plain page address.
func PageURLWithConversation(baseURL, conversationID string) string {
	base := PageURL(baseURL)
	if !ValidConversationID(conversationID) {
		return base
	}
	return base + "&conversation=" + url.QueryEscape(conversationID)
}

// FriendlyError turns a client error into a short Chinese message for the UI.
// It never includes secrets: APIError messages come from the server, which
// redacts them.
func FriendlyError(err error) string {
	if err == nil {
		return ""
	}
	var ae *APIError
	if errors.As(err, &ae) {
		switch ae.Status {
		case 401:
			switch ae.Code {
			case "totp_required":
				if ae.Mode == string(AuthTOTP) {
					return "该设备需要动态密码，请改用「仅动态密码」并输入 6 位动态码"
				}
				return "该设备需要动态密码，请改用「连接密钥 + 动态密码」并输入 6 位动态码"
			case "totp_invalid":
				return "动态码不正确或已过期"
			case "totp_unavailable":
				return "服务端动态密码配置不可用，请在电脑本机控制台重新绑定"
			case "totp_not_configured":
				return "该电脑没有启用「仅动态密码」的设备，请用连接密钥登录"
			default:
				return "连接密钥无效或已失效，请检查后重试"
			}
		case 403:
			return "控制口令失效，请重试"
		case 421:
			return "地址未被服务端允许：请使用固定域名或快速隧道地址，并确认电脑控制台已开启公网访问"
		case 429:
			if ae.RetryAfter > 0 {
				return fmt.Sprintf("尝试过于频繁，请 %d 秒后再试", ae.RetryAfter)
			}
			return "尝试过于频繁，请稍后再试"
		case 503:
			return "服务端访问控制配置异常，请在电脑本机控制台检查"
		default:
			if ae.Message != "" {
				return ae.Message
			}
		}
	}
	msg := err.Error()
	if strings.Contains(msg, "context deadline exceeded") || strings.Contains(msg, "Client.Timeout") {
		return "连接超时，请检查网络与地址"
	}
	return "无法连接：" + msg
}

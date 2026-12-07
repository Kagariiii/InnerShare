package webdavshare

import (
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"com.innershare.app/internal/auth"
)

const (
	// digestNonceTTL 是 Digest nonce 的有效期。过期后返回 stale=true，
	// 客户端会自动用新 nonce 重试。
	digestNonceTTL = 5 * time.Minute
)

// authenticate 处理 Digest 和 Basic 两种认证方式。失败计数统一交给 auth，
// 因此与设备通道、HTTP、SFTP 共用同一套锁定策略。
func (s *Server) authenticate(w http.ResponseWriter, r *http.Request, ip string) bool {
	if locked, remaining := s.auth.Locked(ip); locked {
		s.logWarn("WebDAV 认证被锁定：来源 %s，剩余约 %s", ip, remaining.Round(time.Minute))
		w.Header().Set("Retry-After", strconv.Itoa(int(remaining.Seconds())+1))
		http.Error(w, "尝试次数过多，请稍后再试", http.StatusTooManyRequests)
		return false
	}

	header := strings.TrimSpace(r.Header.Get("Authorization"))
	if header == "" {
		s.challenge(w, false)
		s.logWarn("WebDAV 认证失败：来源 %s，未提供认证信息", ip)
		http.Error(w, "需要登录", http.StatusUnauthorized)
		return false
	}
	if strings.HasPrefix(strings.ToLower(header), "digest ") {
		return s.authenticateDigest(w, r, ip, strings.TrimSpace(header[len("Digest "):]))
	}
	if strings.HasPrefix(strings.ToLower(header), "basic ") {
		return s.authenticateBasic(w, r, ip)
	}
	s.challenge(w, false)
	s.logWarn("WebDAV 认证失败：来源 %s，认证方式不支持", ip)
	http.Error(w, "认证方式不支持", http.StatusUnauthorized)
	return false
}

func (s *Server) authenticateBasic(w http.ResponseWriter, r *http.Request, ip string) bool {
	username, password, ok := r.BasicAuth()
	if !ok {
		s.challenge(w, false)
		http.Error(w, "需要登录", http.StatusUnauthorized)
		return false
	}
	if err := s.auth.Authenticate(ip, username, password); err != nil {
		var locked *auth.LockedError
		if errors.As(err, &locked) {
			s.logWarn("WebDAV 认证被锁定：来源 %s", ip)
			http.Error(w, locked.Error(), http.StatusTooManyRequests)
			return false
		}
		s.challenge(w, false)
		s.logWarn("WebDAV 认证失败：来源 %s", ip)
		http.Error(w, "用户名或密码错误", http.StatusUnauthorized)
		return false
	}
	return true
}

func (s *Server) authenticateDigest(w http.ResponseWriter, r *http.Request, ip, raw string) bool {
	params := parseAuthParams(raw)
	username := params["username"]
	realm := params["realm"]
	nonce := params["nonce"]
	response := strings.ToLower(params["response"])
	uri := params["uri"]
	qop := strings.ToLower(params["qop"])
	algorithm := strings.ToUpper(strings.TrimSpace(params["algorithm"]))

	fail := func(counts bool, stale bool, reason string) bool {
		if counts {
			if locked, _ := s.auth.RecordFailure(ip); locked {
				s.logWarn("WebDAV Digest 认证被锁定：来源 %s", ip)
				http.Error(w, "尝试次数过多，请稍后再试", http.StatusTooManyRequests)
				return false
			}
		}
		s.challenge(w, stale)
		s.logWarn("WebDAV Digest 认证失败：来源 %s，%s", ip, reason)
		http.Error(w, "用户名或密码错误", http.StatusUnauthorized)
		return false
	}

	if realm != auth.DigestRealm {
		return fail(true, false, "realm 不匹配")
	}
	if algorithm != "" && algorithm != "MD5" {
		return fail(true, false, "不支持的算法")
	}
	if username == "" || username != s.auth.Username() {
		return fail(true, false, "用户名错误")
	}
	ha1 := s.auth.DigestHA1Current()
	if ha1 == "" {
		return fail(true, false, "尚未设置访问密码")
	}
	if uri == "" || uri != r.URL.RequestURI() {
		return fail(true, false, "URI 不匹配")
	}
	validNonce, stale := s.nonceStatus(nonce)
	if !validNonce {
		if stale {
			// nonce 过期不是密码错误，不增加失败计数，只提示客户端重试。
			return fail(false, true, "nonce 已过期")
		}
		return fail(true, false, "nonce 无效")
	}
	if qop != "" && qop != "auth" {
		return fail(true, false, "不支持的 qop")
	}

	ha2 := md5Hex(r.Method + ":" + uri)
	var expected string
	if qop == "auth" {
		nc := params["nc"]
		cnonce := params["cnonce"]
		if nc == "" || cnonce == "" {
			return fail(true, false, "缺少 nc 或 cnonce")
		}
		expected = md5Hex(ha1 + ":" + nonce + ":" + nc + ":" + cnonce + ":" + qop + ":" + ha2)
	} else {
		expected = md5Hex(ha1 + ":" + nonce + ":" + ha2)
	}
	if response == "" || !hmac.Equal([]byte(response), []byte(expected)) {
		return fail(true, false, "response 不匹配")
	}

	s.auth.RecordSuccess(ip)
	return true
}

func (s *Server) challenge(w http.ResponseWriter, stale bool) {
	nonce := s.makeNonce()
	value := fmt.Sprintf(`Digest realm="%s", qop="auth", nonce="%s", algorithm=MD5`, auth.DigestRealm, nonce)
	if stale {
		value += ", stale=true"
	}
	w.Header().Add("WWW-Authenticate", value)
	w.Header().Add("WWW-Authenticate", `Basic realm="`+auth.DigestRealm+`", charset="UTF-8"`)
}

// makeNonce 生成带时间戳和 HMAC 的 nonce。服务重启后旧 nonce 自动失效。
func (s *Server) makeNonce() string {
	stamp := strconv.FormatInt(s.now().Unix(), 10)
	random := make([]byte, 12)
	if _, err := rand.Read(random); err != nil {
		sum := sha256.Sum256([]byte(stamp + s.serverID))
		random = sum[:12]
	}
	payload := stamp + ":" + hex.EncodeToString(random)
	mac := hmac.New(sha256.New, s.nonceSecret)
	_, _ = mac.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString([]byte(payload + ":" + hex.EncodeToString(mac.Sum(nil))))
}

func (s *Server) nonceStatus(nonce string) (valid bool, stale bool) {
	decoded, err := base64.RawURLEncoding.DecodeString(nonce)
	if err != nil {
		return false, false
	}
	text := string(decoded)
	index := strings.LastIndexByte(text, ':')
	if index <= 0 {
		return false, false
	}
	payload := text[:index]
	macText := text[index+1:]
	mac := hmac.New(sha256.New, s.nonceSecret)
	_, _ = mac.Write([]byte(payload))
	if !hmac.Equal([]byte(macText), []byte(hex.EncodeToString(mac.Sum(nil)))) {
		return false, false
	}
	parts := strings.SplitN(payload, ":", 2)
	if len(parts) != 2 {
		return false, false
	}
	stamp, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return false, false
	}
	age := s.now().Sub(time.Unix(stamp, 0))
	if age < -2*time.Minute {
		return false, false
	}
	if age > digestNonceTTL {
		return true, true
	}
	return true, false
}

// parseAuthParams 解析 `key="value", key=value` 形式的认证参数。
func parseAuthParams(raw string) map[string]string {
	result := make(map[string]string)
	index := 0
	for index < len(raw) {
		for index < len(raw) && (raw[index] == ' ' || raw[index] == '\t' || raw[index] == ',') {
			index++
		}
		start := index
		for index < len(raw) && raw[index] != '=' && raw[index] != ',' {
			index++
		}
		if index >= len(raw) || raw[index] != '=' {
			break
		}
		key := strings.ToLower(strings.TrimSpace(raw[start:index]))
		index++ // '='
		for index < len(raw) && (raw[index] == ' ' || raw[index] == '\t') {
			index++
		}
		var value string
		if index < len(raw) && raw[index] == '"' {
			index++
			var builder strings.Builder
			for index < len(raw) {
				char := raw[index]
				if char == '\\' && index+1 < len(raw) {
					builder.WriteByte(raw[index+1])
					index += 2
					continue
				}
				if char == '"' {
					index++
					break
				}
				builder.WriteByte(char)
				index++
			}
			value = builder.String()
		} else {
			start = index
			for index < len(raw) && raw[index] != ',' {
				index++
			}
			value = strings.TrimSpace(raw[start:index])
		}
		if key != "" {
			result[key] = value
		}
	}
	return result
}

func md5Hex(value string) string {
	sum := md5.Sum([]byte(value))
	return hex.EncodeToString(sum[:])
}

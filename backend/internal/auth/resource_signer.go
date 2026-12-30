package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// ResourceSigner 为浏览器原生资源请求（<img>/<video>/<iframe> 无法携带 Bearer 头）
// 签发短时效 HMAC 签名，绑定 userID + fileID + 过期时间。
// 签名仅用于「读取已授权文件的内联预览」，不授予任何修改权限（docs/07 §6）。
type ResourceSigner struct {
	secret []byte
	now    func() time.Time
}

// NewResourceSigner 创建资源签名器。
func NewResourceSigner(secret []byte) *ResourceSigner {
	return &ResourceSigner{secret: append([]byte(nil), secret...), now: time.Now}
}

// SetNow 注入时钟（测试使用）。
func (s *ResourceSigner) SetNow(fn func() time.Time) {
	if fn != nil {
		s.now = fn
	}
}

func (s *ResourceSigner) signPayload(userID, fileID uint64, exp int64) string {
	return s.signWithPurpose("preview", userID, fileID, exp)
}

func (s *ResourceSigner) signWithPurpose(purpose string, userID, fileID uint64, exp int64) string {
	mac := hmac.New(sha256.New, s.secret)
	_, _ = fmt.Fprintf(mac, "%s:%d:%d:%d", purpose, userID, fileID, exp)
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// SignPreview 为 fileID 签发预览签名，返回过期 Unix 秒与签名串。
func (s *ResourceSigner) SignPreview(userID, fileID uint64, ttl time.Duration) (exp int64, sig string) {
	if ttl <= 0 {
		ttl = 10 * time.Minute
	}
	exp = s.now().Add(ttl).Unix()
	return exp, s.signPayload(userID, fileID, exp)
}

// VerifyPreview 校验预览签名（常量时间比较，并检查过期）。
func (s *ResourceSigner) VerifyPreview(userID, fileID uint64, exp int64, sig string) bool {
	return s.verifyWithPurpose("preview", userID, fileID, exp, sig)
}

// SignThumb 为 fileID 签发缩略图签名（与预览签名用途隔离），返回过期 Unix 秒与签名串。
func (s *ResourceSigner) SignThumb(userID, fileID uint64, ttl time.Duration) (exp int64, sig string) {
	if ttl <= 0 {
		ttl = 10 * time.Minute
	}
	exp = s.now().Add(ttl).Unix()
	return exp, s.signWithPurpose("thumb", userID, fileID, exp)
}

// VerifyThumb 校验缩略图签名（常量时间比较，并检查过期）。
func (s *ResourceSigner) VerifyThumb(userID, fileID uint64, exp int64, sig string) bool {
	return s.verifyWithPurpose("thumb", userID, fileID, exp, sig)
}

func (s *ResourceSigner) verifyWithPurpose(purpose string, userID, fileID uint64, exp int64, sig string) bool {
	if userID == 0 || fileID == 0 || exp <= 0 || sig == "" {
		return false
	}
	if s.now().Unix() > exp {
		return false
	}
	want := s.signWithPurpose(purpose, userID, fileID, exp)
	if len(want) != len(sig) {
		return false
	}
	return hmac.Equal([]byte(want), []byte(sig))
}

// ---------- 挂载空间内联预览签名（非内容寻址对象，绑定策略 ID + 相对路径） ----------

func (s *ResourceSigner) signMountPayload(userID, policyID uint64, path string, exp int64) string {
	sum := sha256.Sum256([]byte(path))
	mac := hmac.New(sha256.New, s.secret)
	_, _ = fmt.Fprintf(mac, "mount-preview:%d:%d:%d:%s", userID, policyID, exp, hex.EncodeToString(sum[:]))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// SignMountPreview 为挂载空间中的文件签发短时效内联预览签名。
func (s *ResourceSigner) SignMountPreview(userID, policyID uint64, path string, ttl time.Duration) (exp int64, sig string) {
	if ttl <= 0 {
		ttl = 10 * time.Minute
	}
	exp = s.now().Add(ttl).Unix()
	return exp, s.signMountPayload(userID, policyID, path, exp)
}

// VerifyMountPreview 校验挂载空间内联预览签名（常量时间比较，并检查过期与绑定路径）。
func (s *ResourceSigner) VerifyMountPreview(userID, policyID uint64, path string, exp int64, sig string) bool {
	if userID == 0 || policyID == 0 || path == "" || exp <= 0 || sig == "" {
		return false
	}
	if s.now().Unix() > exp {
		return false
	}
	want := s.signMountPayload(userID, policyID, path, exp)
	if len(want) != len(sig) {
		return false
	}
	return hmac.Equal([]byte(want), []byte(sig))
}

// ParseUnix 解析 Unix 秒字符串（空或非法返回 0）。
func ParseUnix(raw string) int64 {
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || v <= 0 {
		return 0
	}
	return v
}

// ---------- 分享解锁令牌（X-Share-Token，docs/04 §3.7 / docs/07 §5） ----------

// sharePasswordFingerprint 取分享密码哈希的短指纹，密码变更后旧解锁令牌自动失效。
func sharePasswordFingerprint(passwordHash string) string {
	if passwordHash == "" {
		return "none"
	}
	sum := sha256.Sum256([]byte("share-pw:" + passwordHash))
	return hex.EncodeToString(sum[:8])
}

func (s *ResourceSigner) signSharePayload(payload string) string {
	mac := hmac.New(sha256.New, s.secret)
	_, _ = fmt.Fprintf(mac, "share-unlock:%s", payload)
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// SignShareToken 为已通过密码校验（或无密码）的分享签发短时效解锁令牌。
// 令牌绑定分享 ID、过期时间与当前密码哈希指纹，无需服务端存储。
func (s *ResourceSigner) SignShareToken(shareID uint64, passwordHash string, ttl time.Duration) string {
	if ttl <= 0 {
		ttl = 2 * time.Hour
	}
	exp := s.now().Add(ttl).Unix()
	payload := fmt.Sprintf("%d:%d:%s", shareID, exp, sharePasswordFingerprint(passwordHash))
	return payload + "." + s.signSharePayload(payload)
}

// VerifyShareToken 校验分享解锁令牌签名与有效期，返回分享 ID 与密码指纹。
func (s *ResourceSigner) VerifyShareToken(token string) (shareID uint64, fingerprint string, ok bool) {
	token = strings.TrimSpace(token)
	idx := strings.LastIndex(token, ".")
	if idx <= 0 || idx == len(token)-1 {
		return 0, "", false
	}
	payload, sig := token[:idx], token[idx+1:]
	want := s.signSharePayload(payload)
	if len(want) != len(sig) || !hmac.Equal([]byte(want), []byte(sig)) {
		return 0, "", false
	}
	parts := strings.Split(payload, ":")
	if len(parts) != 3 {
		return 0, "", false
	}
	id, err := strconv.ParseUint(parts[0], 10, 64)
	if err != nil || id == 0 {
		return 0, "", false
	}
	exp, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || s.now().Unix() > exp {
		return 0, "", false
	}
	return id, parts[2], true
}

// ShareTokenMatches 判断令牌中的密码指纹是否与当前分享密码哈希一致。
func ShareTokenMatches(fingerprint, passwordHash string) bool {
	want := sharePasswordFingerprint(passwordHash)
	return len(want) == len(fingerprint) && hmac.Equal([]byte(want), []byte(fingerprint))
}

// ---------- 隐私空间解锁令牌（X-Privacy-Token，docs/04 §3.10 / docs/07 §5） ----------

// PrivacyTokenClaims 是隐私解锁令牌携带的声明（无服务端会话存储）。
type PrivacyTokenClaims struct {
	UserID    uint64
	FolderID  uint64
	Version   int
	IssuedAt  int64
	ExpiresAt int64
}

func (s *ResourceSigner) signPrivacyPayload(payload string) string {
	mac := hmac.New(sha256.New, s.secret)
	_, _ = fmt.Fprintf(mac, "privacy-unlock:%s", payload)
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// SignPrivacyToken 签发隐私空间解锁令牌。
// 绑定用户、文件夹、门禁版本号（token_version，改密 / 手动上锁时递增使旧令牌失效）、签发 / 过期时间。
func (s *ResourceSigner) SignPrivacyToken(userID, folderID uint64, version int, iat time.Time, ttl time.Duration) string {
	if ttl <= 0 {
		ttl = 15 * time.Minute
	}
	if iat.IsZero() {
		iat = s.now()
	}
	exp := iat.Add(ttl).Unix()
	payload := fmt.Sprintf("%d:%d:%d:%d:%d", userID, folderID, version, iat.Unix(), exp)
	return payload + "." + s.signPrivacyPayload(payload)
}

// VerifyPrivacyToken 校验隐私解锁令牌签名与有效期（不检查版本号，版本由业务层与数据库比对）。
func (s *ResourceSigner) VerifyPrivacyToken(token string) (PrivacyTokenClaims, bool) {
	claims, sigOK, expired := s.DecodePrivacyToken(token)
	if !sigOK || expired {
		return PrivacyTokenClaims{}, false
	}
	return claims, true
}

// DecodePrivacyToken 解析并校验隐私令牌签名（忽略过期），返回声明、签名是否有效、是否已过期。
func (s *ResourceSigner) DecodePrivacyToken(token string) (claims PrivacyTokenClaims, sigOK bool, expired bool) {
	token = strings.TrimSpace(token)
	idx := strings.LastIndex(token, ".")
	if idx <= 0 || idx == len(token)-1 {
		return claims, false, false
	}
	payload, sig := token[:idx], token[idx+1:]
	want := s.signPrivacyPayload(payload)
	if len(want) != len(sig) || !hmac.Equal([]byte(want), []byte(sig)) {
		return claims, false, false
	}
	parts := strings.Split(payload, ":")
	if len(parts) != 5 {
		return claims, false, false
	}
	uid, err1 := strconv.ParseUint(parts[0], 10, 64)
	fid, err2 := strconv.ParseUint(parts[1], 10, 64)
	ver, err3 := strconv.Atoi(parts[2])
	iat, err4 := strconv.ParseInt(parts[3], 10, 64)
	exp, err5 := strconv.ParseInt(parts[4], 10, 64)
	if err1 != nil || err2 != nil || err3 != nil || err4 != nil || err5 != nil || uid == 0 || fid == 0 {
		return PrivacyTokenClaims{}, false, false
	}
	claims = PrivacyTokenClaims{UserID: uid, FolderID: fid, Version: ver, IssuedAt: iat, ExpiresAt: exp}
	return claims, true, s.now().Unix() > exp
}

// ---------- 便签附件稳定签名（markdown 内嵌图片 / 附件链接） ----------

func (s *ResourceSigner) attachmentSig(userID, fileID uint64) string {
	mac := hmac.New(sha256.New, s.secret)
	_, _ = fmt.Fprintf(mac, "note-attachment:%d:%d", userID, fileID)
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// SignNoteAttachment 为便签附件签发稳定签名（不随访问过期；文件删除后自然失效）。
func (s *ResourceSigner) SignNoteAttachment(userID, fileID uint64) string {
	return s.attachmentSig(userID, fileID)
}

// VerifyNoteAttachment 校验便签附件签名（常量时间比较）。
func (s *ResourceSigner) VerifyNoteAttachment(userID, fileID uint64, sig string) bool {
	if userID == 0 || fileID == 0 || sig == "" {
		return false
	}
	want := s.attachmentSig(userID, fileID)
	return len(want) == len(sig) && hmac.Equal([]byte(want), []byte(sig))
}

// ---------- 便签引用网盘文件稳定签名（markdown 内嵌网盘图片 / 文件链接） ----------

func (s *ResourceSigner) noteFileSig(userID, fileID uint64) string {
	mac := hmac.New(sha256.New, s.secret)
	_, _ = fmt.Fprintf(mac, "note-file:%d:%d", userID, fileID)
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// SignNoteFile 为便签内引用的网盘文件签发稳定签名（与便签附件签名用途隔离；文件删除或移入隐私空间后访问自然失效）。
func (s *ResourceSigner) SignNoteFile(userID, fileID uint64) string {
	return s.noteFileSig(userID, fileID)
}

// VerifyNoteFile 校验便签引用网盘文件的稳定签名（常量时间比较）。
func (s *ResourceSigner) VerifyNoteFile(userID, fileID uint64, sig string) bool {
	if userID == 0 || fileID == 0 || sig == "" {
		return false
	}
	want := s.noteFileSig(userID, fileID)
	return len(want) == len(sig) && hmac.Equal([]byte(want), []byte(sig))
}

// ---------- 聊天文件消息稳定签名（<img>/<a> 无法携带 Bearer，凭 uid + sig 访问） ----------

func (s *ResourceSigner) chatFileSig(userID, fileID uint64) string {
	mac := hmac.New(sha256.New, s.secret)
	_, _ = fmt.Fprintf(mac, "chat-file:%d:%d", userID, fileID)
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// SignChatFile 为聊天文件消息签发稳定签名（与便签 / 预览签名用途隔离；下载时仍校验会话成员身份）。
func (s *ResourceSigner) SignChatFile(userID, fileID uint64) string {
	return s.chatFileSig(userID, fileID)
}

// VerifyChatFile 校验聊天文件消息稳定签名（常量时间比较）。
func (s *ResourceSigner) VerifyChatFile(userID, fileID uint64, sig string) bool {
	if userID == 0 || fileID == 0 || sig == "" {
		return false
	}
	want := s.chatFileSig(userID, fileID)
	return len(want) == len(sig) && hmac.Equal([]byte(want), []byte(sig))
}

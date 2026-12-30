// Package handlers —— 凭据端点（取代 v1 的主口令端点，issue #13）。
//
// 主口令时代的端点在这里重新表达，但语义完全不同：
//
//	旧                                  新
//	GET  /api/backup/master-password    GET  /api/credentials/status
//	POST /api/backup/master-password    POST /api/credentials/reset
//	POST /api/backup/unlock             （无对应物——v1 迁移链已整体删除）
//	POST /api/backup/lock               （无对应物——没有"锁"这个概念）
//
// reset 是破坏性的：它删掉 keystore 里的 master key 并清空全部凭据，
// 用户之后要重新填一遍 LLM Key / 备份凭据。所以它不做隐式确认，
// 由前端负责弹确认框。
package handlers

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"little-timer/internal/domain"
	"little-timer/internal/log"
)

// CredentialsStatus 返回凭据子系统健康度。
//
// 200 + domain.CredentialStatus。载入失败态（磁盘有 secret.db 但 master key
// 不在托管中 / 解封失败）也返 200，且 backend="unavailable" + detail 非空——
// 不把"读不出凭据"谎报成"没有凭据"，否则前端会引导用户去重新填写，掩盖掉
// 真正的环境问题（keyring 被重置等）。
func CredentialsStatus(c *gin.Context) {
	a := appFromCtx(c)
	c.JSON(http.StatusOK, a.CredentialStatus())
}

// CredentialsReset 清空全部凭据并重建 master key。
//
// 副作用（顺序固定）：
//  1. DeleteMasterKey + EnsureMasterKey —— 换一把全新的 master key；
//     旧 key 加密的一切都再也解不开，这是"重置"的本质。
//     （Windows DPAPI 后端两方法均 no-op，链路由第 2 步的 store 写入兜底。）
//  2. 干净态：Secrets().Clear() —— 落一份空的 v2 envelope，确认新 key 的
//     读写链路通。载入失败态（磁盘 blob 解不开，如拷自另一台机器/账户）：
//     改走 Secrets().Reset() —— 绕过写路径拒绝，擦除 cache、清掉
//     loadFailure 并物理删除 secret 文件（spec W5）。此处不能再 Clear：
//     失败态下 Clear 会被拒绝而把用户 500 锁死，Reset 清盘才是逃生通道，
//     重置后首次 Store 重新落盘，等价于新装。
//  3. 清 SQLite 侧的 has_* 标记与旧 * _encrypted / 主口令标记列 ——
//     否则重置后 settings 仍声称"有凭据"，下次保存会把凭据写进一个
//     与 master key 无关的 store。
//
// 204 无内容。失败一律 5xx（调用方是显式的用户操作，不是静默重试）。
func CredentialsReset(c *gin.Context) {
	// 重置的实现住在 app 层（App.ResetCredentials），HTTP 与 Wails 绑定共用
	// 同一份：安卓此前没有这个出口，而"盘上有 blob、key 不在托管中"在安卓
	// 只有重置能解。失败文案由 app 层的哨兵决定，此处只做 HTTP 包装。
	if err := appFromCtx(c).ResetCredentials(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false, "error": "重置失败：" + err.Error(),
		})
		return
	}
	log.Info("credentials.reset ok", "method", "credentials.reset")
	c.Status(http.StatusNoContent)
}

// CredentialsUnlock POST /api/credentials/unlock —— 主动唤起系统密钥环的
// 原生解锁对话框(KDE 上是 KWallet 的钱包解锁框,GNOME 上是 gnome-keyring
// 的口令框)。前端调它来把"密钥环已锁定、云同步不可用"变成用户可操作的一步。
//
// 契约:
//   - 200 + CredentialStatus  —— 解锁完成(或后端本来就没有"锁"这个概念);
//   - 409 + code="unlock_failed" —— 用户取消对话框 / 解锁后仍锁定 / 等待超时;
//   - 错误文本只含原因,绝不含凭据材料。
func CredentialsUnlock(c *gin.Context) {
	a := appFromCtx(c)
	st, err := a.UnlockCredentials()
	if err != nil {
		log.Warn("credentials.unlock failed", "error", err.Error())
		c.JSON(http.StatusConflict, gin.H{
			"success": false,
			"code":    "unlock_failed",
			"error":   "解锁系统密钥环失败：" + err.Error(),
			"detail":  err.Error(),
		})
		return
	}
	log.Info("credentials.unlock ok", "backend", st.Backend)
	c.JSON(http.StatusOK, st)
}

var _ = domain.CredentialStatus{}

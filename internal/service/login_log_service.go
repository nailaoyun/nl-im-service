/**
 * package service
 * 作用：登录日志服务
 */
package service

import (
	"time"
	"xk-websocket-v2/internal/model"
	"xk-websocket-v2/internal/utils"

	"gorm.io/gorm"
)

// LoginLogService 登录日志服务
type LoginLogService struct {
	DB *gorm.DB
}

// LoginLogSvc 全局单例
var LoginLogSvc *LoginLogService

/**
 * InitLoginLogService
 * 功能：初始化登录日志服务
 */
func InitLoginLogService(db *gorm.DB) {
	LoginLogSvc = &LoginLogService{DB: db}
}

/**
 * LogLogin
 * 功能：记录登录日志
 * @param account 登录账号
 * @param userID 用户ID（失败为"0"）
 * @param ip IP地址
 * @param success 是否成功
 */
func (s *LoginLogService) LogLogin(account, userID, ip string, success bool) {
	// 获取IP归属地
	location := utils.GetIPLocation(ip)

	// 创建登录日志
	log := model.LoginLog{
		Account:    account,
		UserID:     userID,
		Location:   location,
		IP:         ip,
		Success:    success,
		LoginTime:  time.Now(),
	}

	// 异步写入数据库
	go s.DB.Create(&log)
}


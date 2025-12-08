/**
 * package service
 * 作用：朋友圈业务逻辑服务
 */
package service

import (
	"encoding/json"
	"errors"
	"log"
	"time"
	"xk-websocket-v2/internal/model"

	"gorm.io/gorm"
)

// MomentService 朋友圈服务结构体
type MomentService struct {
	DB *gorm.DB
}

// MomentSvc 全局单例
var MomentSvc *MomentService

/**
 * InitMomentService
 * 功能：初始化朋友圈服务
 */
func InitMomentService(db *gorm.DB) {
	MomentSvc = &MomentService{DB: db}
}

// ==========================================
// 动态相关方法
// ==========================================

/**
 * CreateMoment
 * 功能：发布动态
 */
func (s *MomentService) CreateMoment(userID string, req *model.CreateMomentReq) (*model.Moment, error) {
	// 序列化数组字段为 JSON
	mediaURLsJSON, _ := json.Marshal(req.MediaURLs)
	visibleUserIDsJSON, _ := json.Marshal(req.VisibleUserIDs)
	mentionUserIDsJSON, _ := json.Marshal(req.MentionUserIDs)
	topicTagsJSON, _ := json.Marshal(req.TopicTags)

	moment := &model.Moment{
		UserID:         userID,
		Content:        req.Content,
		MediaType:      req.MediaType,
		MediaURLs:      string(mediaURLsJSON),
		Location:       req.Location,
		Visibility:     req.Visibility,
		VisibleUserIDs: string(visibleUserIDsJSON),
		MentionUserIDs: string(mentionUserIDsJSON),
		TopicTags:      string(topicTagsJSON),
	}

	if err := s.DB.Create(moment).Error; err != nil {
		return nil, err
	}

	// 处理@用户通知
	if len(req.MentionUserIDs) > 0 {
		go s.createMentionNotifications(userID, moment.ID, req.MentionUserIDs)
	}

	// 加载用户信息
	s.loadMomentUser(moment)

	return moment, nil
}

/**
 * DeleteMoment
 * 功能：删除动态（软删除）
 */
func (s *MomentService) DeleteMoment(userID string, momentID uint) error {
	result := s.DB.Model(&model.Moment{}).
		Where("id = ? AND user_id = ?", momentID, userID).
		Update("is_deleted", true)

	if result.RowsAffected == 0 {
		return errors.New("动态不存在或无权删除")
	}
	return result.Error
}

/**
 * GetMomentDetail
 * 功能：获取动态详情（含权限校验）
 */
func (s *MomentService) GetMomentDetail(viewerID string, momentID uint) (*model.Moment, error) {
	var moment model.Moment
	if err := s.DB.Where("id = ? AND is_deleted = ?", momentID, false).First(&moment).Error; err != nil {
		return nil, err
	}

	// 检查可见性权限
	if !s.checkVisibility(&moment, viewerID) {
		return nil, errors.New("无权查看该动态")
	}

	// 加载关联数据
	s.loadMomentUser(&moment)
	s.loadMomentLikes(&moment, viewerID)
	s.loadMomentComments(&moment)

	return &moment, nil
}

/**
 * GetFriendsMoments
 * 功能：获取好友动态列表（含可见性过滤）
 */
func (s *MomentService) GetFriendsMoments(userID string, page, pageSize int) ([]model.Moment, int64, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 50 {
		pageSize = 20
	}
	offset := (page - 1) * pageSize

	// 获取好友ID列表
	friendIDs := s.getFriendIDs(userID)
	// 加上自己的ID，可以看到自己的动态
	friendIDs = append(friendIDs, userID)

	var total int64
	var moments []model.Moment

	// 查询动态（包含公开和好友可见的）
	query := s.DB.Model(&model.Moment{}).
		Where("is_deleted = ?", false).
		Where("user_id IN ?", friendIDs)

	// 统计总数
	query.Count(&total)

	// 分页查询
	if err := query.Order("created_at DESC").
		Offset(offset).
		Limit(pageSize).
		Find(&moments).Error; err != nil {
		return nil, 0, err
	}

	// 过滤可见性并加载关联数据
	var visibleMoments []model.Moment
	for i := range moments {
		if s.checkVisibility(&moments[i], userID) {
			s.loadMomentUser(&moments[i])
			s.loadMomentLikes(&moments[i], userID)
			s.loadMomentComments(&moments[i])
			visibleMoments = append(visibleMoments, moments[i])
		}
	}

	return visibleMoments, total, nil
}

/**
 * GetUserMoments
 * 功能：获取指定用户的动态列表
 */
func (s *MomentService) GetUserMoments(viewerID, targetUserID string, page, pageSize int) ([]model.Moment, int64, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 50 {
		pageSize = 20
	}
	offset := (page - 1) * pageSize

	var total int64
	var moments []model.Moment

	query := s.DB.Model(&model.Moment{}).
		Where("user_id = ? AND is_deleted = ?", targetUserID, false)

	query.Count(&total)

	if err := query.Order("created_at DESC").
		Offset(offset).
		Limit(pageSize).
		Find(&moments).Error; err != nil {
		return nil, 0, err
	}

	// 过滤可见性并加载关联数据
	var visibleMoments []model.Moment
	for i := range moments {
		if s.checkVisibility(&moments[i], viewerID) {
			s.loadMomentUser(&moments[i])
			s.loadMomentLikes(&moments[i], viewerID)
			s.loadMomentComments(&moments[i])
			visibleMoments = append(visibleMoments, moments[i])
		}
	}

	return visibleMoments, total, nil
}

// ==========================================
// 点赞相关方法
// ==========================================

/**
 * LikeMoment
 * 功能：点赞动态
 */
func (s *MomentService) LikeMoment(userID string, momentID uint) error {
	// 检查动态是否存在
	var moment model.Moment
	if err := s.DB.Where("id = ? AND is_deleted = ?", momentID, false).First(&moment).Error; err != nil {
		return errors.New("动态不存在")
	}

	// 检查是否已点赞
	var existingLike model.MomentLike
	if err := s.DB.Where("moment_id = ? AND user_id = ?", momentID, userID).First(&existingLike).Error; err == nil {
		return errors.New("已点赞过该动态")
	}

	// 开启事务
	tx := s.DB.Begin()

	// 创建点赞记录
	like := model.MomentLike{
		MomentID: momentID,
		UserID:   userID,
	}
	if err := tx.Create(&like).Error; err != nil {
		tx.Rollback()
		return err
	}

	// 更新动态点赞数
	if err := tx.Model(&model.Moment{}).Where("id = ?", momentID).
		UpdateColumn("like_count", gorm.Expr("like_count + 1")).Error; err != nil {
		tx.Rollback()
		return err
	}

	tx.Commit()

	// 发送通知（异步）
	if moment.UserID != userID {
		go s.createNotification(moment.UserID, userID, momentID, model.MomentNotifTypeLike, nil)
	}

	return nil
}

/**
 * UnlikeMoment
 * 功能：取消点赞
 */
func (s *MomentService) UnlikeMoment(userID string, momentID uint) error {
	tx := s.DB.Begin()

	// 删除点赞记录
	result := tx.Where("moment_id = ? AND user_id = ?", momentID, userID).Delete(&model.MomentLike{})
	if result.RowsAffected == 0 {
		tx.Rollback()
		return errors.New("未点赞过该动态")
	}

	// 更新动态点赞数
	if err := tx.Model(&model.Moment{}).Where("id = ?", momentID).
		UpdateColumn("like_count", gorm.Expr("like_count - 1")).Error; err != nil {
		tx.Rollback()
		return err
	}

	return tx.Commit().Error
}

/**
 * GetMomentLikes
 * 功能：获取动态的点赞列表
 */
func (s *MomentService) GetMomentLikes(momentID uint) ([]model.MomentLike, error) {
	var likes []model.MomentLike
	if err := s.DB.Where("moment_id = ?", momentID).
		Order("created_at DESC").
		Find(&likes).Error; err != nil {
		return nil, err
	}

	// 加载用户信息
	for i := range likes {
		var user model.User
		if err := s.DB.Where("id = ?", likes[i].UserID).First(&user).Error; err == nil {
			user.Password = ""
			likes[i].User = &user
		}
	}

	return likes, nil
}

// ==========================================
// 评论相关方法
// ==========================================

/**
 * CreateComment
 * 功能：发表评论/回复
 */
func (s *MomentService) CreateComment(userID string, momentID uint, req *model.CreateCommentReq) (*model.MomentComment, error) {
	// 检查动态是否存在
	var moment model.Moment
	if err := s.DB.Where("id = ? AND is_deleted = ?", momentID, false).First(&moment).Error; err != nil {
		return nil, errors.New("动态不存在")
	}

	comment := &model.MomentComment{
		MomentID: momentID,
		UserID:   userID,
		Content:  req.Content,
	}

	// 如果是回复评论
	var replyToUserID string
	if req.ReplyToCommentID != nil {
		var replyComment model.MomentComment
		if err := s.DB.Where("id = ? AND is_deleted = ?", *req.ReplyToCommentID, false).First(&replyComment).Error; err != nil {
			return nil, errors.New("回复的评论不存在")
		}
		comment.ReplyToCommentID = req.ReplyToCommentID
		comment.ReplyToUserID = replyComment.UserID
		replyToUserID = replyComment.UserID
	}

	// 开启事务
	tx := s.DB.Begin()

	if err := tx.Create(comment).Error; err != nil {
		tx.Rollback()
		return nil, err
	}

	// 更新动态评论数
	if err := tx.Model(&model.Moment{}).Where("id = ?", momentID).
		UpdateColumn("comment_count", gorm.Expr("comment_count + 1")).Error; err != nil {
		tx.Rollback()
		return nil, err
	}

	tx.Commit()

	// 发送通知（异步）
	go func() {
		if req.ReplyToCommentID != nil && replyToUserID != userID {
			// 回复评论通知
			s.createNotification(replyToUserID, userID, momentID, model.MomentNotifTypeReply, &comment.ID)
		} else if moment.UserID != userID {
			// 评论动态通知
			s.createNotification(moment.UserID, userID, momentID, model.MomentNotifTypeComment, &comment.ID)
		}
	}()

	// 加载用户信息
	s.loadCommentUser(comment)

	return comment, nil
}

/**
 * DeleteComment
 * 功能：删除评论
 */
func (s *MomentService) DeleteComment(userID string, commentID uint) error {
	// 查找评论
	var comment model.MomentComment
	if err := s.DB.Where("id = ? AND is_deleted = ?", commentID, false).First(&comment).Error; err != nil {
		return errors.New("评论不存在")
	}

	// 检查权限（评论者或动态作者可以删除）
	var moment model.Moment
	s.DB.Where("id = ?", comment.MomentID).First(&moment)

	if comment.UserID != userID && moment.UserID != userID {
		return errors.New("无权删除该评论")
	}

	// 开启事务
	tx := s.DB.Begin()

	// 软删除评论
	if err := tx.Model(&comment).Update("is_deleted", true).Error; err != nil {
		tx.Rollback()
		return err
	}

	// 更新动态评论数
	if err := tx.Model(&model.Moment{}).Where("id = ?", comment.MomentID).
		UpdateColumn("comment_count", gorm.Expr("comment_count - 1")).Error; err != nil {
		tx.Rollback()
		return err
	}

	return tx.Commit().Error
}

/**
 * GetMomentComments
 * 功能：获取动态的评论列表
 */
func (s *MomentService) GetMomentComments(momentID uint) ([]model.MomentComment, error) {
	var comments []model.MomentComment
	if err := s.DB.Where("moment_id = ? AND is_deleted = ?", momentID, false).
		Order("created_at ASC").
		Find(&comments).Error; err != nil {
		return nil, err
	}

	// 加载用户信息
	for i := range comments {
		s.loadCommentUser(&comments[i])
	}

	return comments, nil
}

// ==========================================
// 通知相关方法
// ==========================================

/**
 * GetNotifications
 * 功能：获取通知列表
 */
func (s *MomentService) GetNotifications(userID string, page, pageSize int) ([]model.MomentNotification, int64, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 50 {
		pageSize = 20
	}
	offset := (page - 1) * pageSize

	var total int64
	var notifications []model.MomentNotification

	query := s.DB.Model(&model.MomentNotification{}).Where("user_id = ?", userID)
	query.Count(&total)

	if err := query.Order("created_at DESC").
		Offset(offset).
		Limit(pageSize).
		Find(&notifications).Error; err != nil {
		return nil, 0, err
	}

	// 加载关联数据
	for i := range notifications {
		s.loadNotificationData(&notifications[i])
	}

	return notifications, total, nil
}

/**
 * MarkNotificationsRead
 * 功能：标记通知为已读
 */
func (s *MomentService) MarkNotificationsRead(userID string, ids []uint) error {
	return s.DB.Model(&model.MomentNotification{}).
		Where("user_id = ? AND id IN ?", userID, ids).
		Update("is_read", true).Error
}

/**
 * MarkAllNotificationsRead
 * 功能：标记所有通知为已读
 */
func (s *MomentService) MarkAllNotificationsRead(userID string) error {
	return s.DB.Model(&model.MomentNotification{}).
		Where("user_id = ? AND is_read = ?", userID, false).
		Update("is_read", true).Error
}

/**
 * GetUnreadCount
 * 功能：获取未读通知数量
 */
func (s *MomentService) GetUnreadCount(userID string) (int64, error) {
	var count int64
	err := s.DB.Model(&model.MomentNotification{}).
		Where("user_id = ? AND is_read = ?", userID, false).
		Count(&count).Error
	return count, err
}

// ==========================================
// 内部辅助方法
// ==========================================

/**
 * checkVisibility
 * 功能：检查动态对某用户是否可见
 */
func (s *MomentService) checkVisibility(moment *model.Moment, viewerID string) bool {
	// 作者自己总是可见
	if moment.UserID == viewerID {
		return true
	}

	switch moment.Visibility {
	case model.MomentVisibilityPublic:
		// 公开，所有人可见
		return true

	case model.MomentVisibilityFriendsOnly:
		// 仅好友可见
		return s.isFriend(moment.UserID, viewerID)

	case model.MomentVisibilityPartialVisible:
		// 部分好友可见
		var visibleIDs []string
		json.Unmarshal([]byte(moment.VisibleUserIDs), &visibleIDs)
		for _, id := range visibleIDs {
			if id == viewerID {
				return true
			}
		}
		return false

	case model.MomentVisibilityPartialHidden:
		// 部分好友不可见
		if !s.isFriend(moment.UserID, viewerID) {
			return false
		}
		var hiddenIDs []string
		json.Unmarshal([]byte(moment.VisibleUserIDs), &hiddenIDs)
		for _, id := range hiddenIDs {
			if id == viewerID {
				return false
			}
		}
		return true

	default:
		return false
	}
}

/**
 * isFriend
 * 功能：检查两个用户是否是好友关系
 */
func (s *MomentService) isFriend(userID1, userID2 string) bool {
	var count int64
	s.DB.Model(&model.UserContact{}).
		Where("user_id = ? AND contact_id = ?", userID1, userID2).
		Count(&count)
	return count > 0
}

/**
 * getFriendIDs
 * 功能：获取用户的所有好友ID
 */
func (s *MomentService) getFriendIDs(userID string) []string {
	var contacts []model.UserContact
	s.DB.Where("user_id = ?", userID).Find(&contacts)

	ids := make([]string, 0, len(contacts))
	for _, c := range contacts {
		ids = append(ids, c.ContactID)
	}
	return ids
}

/**
 * loadMomentUser
 * 功能：加载动态的发布者信息
 */
func (s *MomentService) loadMomentUser(moment *model.Moment) {
	var user model.User
	if err := s.DB.Where("id = ?", moment.UserID).First(&user).Error; err == nil {
		user.Password = ""
		moment.User = &user
	}
}

/**
 * loadMomentLikes
 * 功能：加载动态的点赞列表，并判断当前用户是否已点赞
 */
func (s *MomentService) loadMomentLikes(moment *model.Moment, viewerID string) {
	var likes []model.MomentLike
	s.DB.Where("moment_id = ?", moment.ID).
		Order("created_at DESC").
		Limit(10). // 只加载最近10个点赞
		Find(&likes)

	for i := range likes {
		var user model.User
		if err := s.DB.Where("id = ?", likes[i].UserID).First(&user).Error; err == nil {
			user.Password = ""
			likes[i].User = &user
		}
		if likes[i].UserID == viewerID {
			moment.IsLiked = true
		}
	}

	moment.Likes = likes

	// 如果没有在前10个点赞中找到，再单独查询是否已点赞
	if !moment.IsLiked && viewerID != "" {
		var count int64
		s.DB.Model(&model.MomentLike{}).
			Where("moment_id = ? AND user_id = ?", moment.ID, viewerID).
			Count(&count)
		moment.IsLiked = count > 0
	}
}

/**
 * loadMomentComments
 * 功能：加载动态的评论列表
 */
func (s *MomentService) loadMomentComments(moment *model.Moment) {
	var comments []model.MomentComment
	s.DB.Where("moment_id = ? AND is_deleted = ?", moment.ID, false).
		Order("created_at ASC").
		Find(&comments)

	for i := range comments {
		s.loadCommentUser(&comments[i])
	}

	moment.Comments = comments
}

/**
 * loadCommentUser
 * 功能：加载评论的用户信息
 */
func (s *MomentService) loadCommentUser(comment *model.MomentComment) {
	var user model.User
	if err := s.DB.Where("id = ?", comment.UserID).First(&user).Error; err == nil {
		user.Password = ""
		comment.User = &user
	}

	if comment.ReplyToUserID != "" {
		var replyUser model.User
		if err := s.DB.Where("id = ?", comment.ReplyToUserID).First(&replyUser).Error; err == nil {
			replyUser.Password = ""
			comment.ReplyToUser = &replyUser
		}
	}
}

/**
 * loadNotificationData
 * 功能：加载通知的关联数据
 */
func (s *MomentService) loadNotificationData(notif *model.MomentNotification) {
	// 加载发送者信息
	var fromUser model.User
	if err := s.DB.Where("id = ?", notif.FromUserID).First(&fromUser).Error; err == nil {
		fromUser.Password = ""
		notif.FromUser = &fromUser
	}

	// 加载动态信息
	var moment model.Moment
	if err := s.DB.Where("id = ?", notif.MomentID).First(&moment).Error; err == nil {
		notif.Moment = &moment
	}

	// 加载评论信息
	if notif.CommentID != nil {
		var comment model.MomentComment
		if err := s.DB.Where("id = ?", *notif.CommentID).First(&comment).Error; err == nil {
			notif.Comment = &comment
		}
	}
}

/**
 * createNotification
 * 功能：创建通知并推送（带去重检查）
 */
func (s *MomentService) createNotification(toUserID, fromUserID string, momentID uint, notifType int8, commentID *uint) {
	// 去重检查：5秒内相同的通知视为重复
	var existing model.MomentNotification
	query := s.DB.Where(
		"user_id = ? AND from_user_id = ? AND moment_id = ? AND type = ? AND created_at > ?",
		toUserID, fromUserID, momentID, notifType, time.Now().Add(-5*time.Second),
	)
	// 如果有 commentID，也加入去重条件
	if commentID != nil {
		query = query.Where("comment_id = ?", *commentID)
	}
	if err := query.First(&existing).Error; err == nil {
		// 已存在相同通知，跳过创建
		log.Printf("🔄 跳过重复朋友圈通知: to=%s from=%s moment=%d type=%d", toUserID, fromUserID, momentID, notifType)
		return
	}

	notif := &model.MomentNotification{
		UserID:     toUserID,
		FromUserID: fromUserID,
		MomentID:   momentID,
		Type:       notifType,
		CommentID:  commentID,
	}

	if err := s.DB.Create(notif).Error; err != nil {
		log.Printf("❌ 创建朋友圈通知失败: %v", err)
		return
	}

	// 通过 WebSocket 推送实时通知
	s.sendRealtimeNotification(notif)
}

/**
 * createMentionNotifications
 * 功能：为@的用户创建通知
 */
func (s *MomentService) createMentionNotifications(fromUserID string, momentID uint, mentionUserIDs []string) {
	for _, userID := range mentionUserIDs {
		if userID != fromUserID {
			s.createNotification(userID, fromUserID, momentID, model.MomentNotifTypeMention, nil)
		}
	}
}

/**
 * sendRealtimeNotification
 * 功能：通过 WebSocket 推送实时通知
 */
func (s *MomentService) sendRealtimeNotification(notif *model.MomentNotification) {
	if ChatSvc == nil {
		return
	}

	// 加载关联数据
	s.loadNotificationData(notif)

	// 构建通知类型字符串
	var typeStr string
	switch notif.Type {
	case model.MomentNotifTypeLike:
		typeStr = "like"
	case model.MomentNotifTypeComment:
		typeStr = "comment"
	case model.MomentNotifTypeReply:
		typeStr = "reply"
	case model.MomentNotifTypeMention:
		typeStr = "mention"
	}

	// 构建推送消息
	payload := model.MomentNotifPayload{
		Type:     typeStr,
		MomentID: notif.MomentID,
		FromUser: notif.FromUser,
	}

	if notif.Comment != nil {
		payload.Content = notif.Comment.Content
		payload.CommentID = notif.Comment.ID
	}

	pushMsg := model.WsPayload{
		RequestType: "moment_notification",
		Data:        payload,
	}

	msgBytes, _ := json.Marshal(pushMsg)
	ChatSvc.DispatchMessage(notif.UserID, msgBytes)

	log.Printf("📢 [朋友圈] 推送通知: To=%s Type=%s", notif.UserID, typeStr)
}

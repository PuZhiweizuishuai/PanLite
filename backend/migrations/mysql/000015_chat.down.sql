-- 000015_chat（回滚）：移除聊天会话 / 成员 / 消息表
DROP TABLE IF EXISTS `messages`;
DROP TABLE IF EXISTS `conversation_members`;
DROP TABLE IF EXISTS `conversations`;

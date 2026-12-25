// Console i18n (M10): two complete message catalogs (English and
// Simplified Chinese) behind one lookup. The browser's language is a
// cookie (admin_lang, set through /lang/{code}); the default is
// zh-CN, and unknown keys or languages fall back to English.
package admin

import (
	"fmt"
	"net/http"
	"strings"
)

// Languages the console speaks.
const (
	LangZh      = "zh-CN"
	LangEn      = "en"
	langCookie  = "admin_lang"
	defaultLang = LangZh
)

// catalog is one language's message table: key → text. Messages with
// a %s (or %d) are formatted with the lookup's arguments.
type catalog map[string]string

// enCatalog is the English source catalog.
var enCatalog = catalog{
	// Common / layout.
	"brand_sub":         "admin",
	"nav_tunnels":       "Tunnels",
	"nav_jobs":          "Jobs",
	"nav_logs":          "Logs",
	"nav_live":          "Live",
	"nav_export":        "Export",
	"nav_users":         "Users",
	"nav_new_tunnel":    "+ New tunnel",
	"sign_out":          "Sign out",
	"lang_switch":       "中文",
	"btn_working":       "Working…",
	"details":           "details",
	"delete":            "Delete",
	"yes":               "yes",
	"badge_online":      "online",
	"badge_offline":     "offline",
	"badge_deleted":     "deleted",
	"badge_you":         "you",
	"badge_attached":    "attached",
	"badge_registering": "registering",
	"back_dashboard":    "Back to the dashboard",

	// Certificate states.
	"cert_state_-":         "-",
	"cert_state_ready":     "ready",
	"cert_state_issuing":   "issuing",
	"cert_state_challenge": "challenge",
	"cert_state_renewing":  "renewing",
	"cert_state_failed":    "failed",

	// Job statuses.
	"job_status_pending":   "pending",
	"job_status_running":   "running",
	"job_status_done":      "done",
	"job_status_failed":    "failed",
	"job_status_abandoned": "abandoned",

	// Dashboard.
	"title_dashboard": "Dashboard",
	"card_online":     "tunnels online",
	"card_active":     "active connections",
	"card_pending":    "pending jobs",
	"card_rate":       "rate-limited events",
	"th_hostname":     "Hostname",
	"th_state":        "State",
	"th_certificate":  "Certificate",
	"th_expiry":       "Expiry",
	"th_bridges":      "Bridges",
	"th_claimed":      "Claimed routes",
	"th_created":      "Created",
	"th_last_seen":    "Last connected",
	"th_actions":      "Actions",
	"empty_tunnels":   "No tunnels yet.",

	// Tunnel detail.
	"tunnel_title":    "Tunnel %s",
	"sec_record":      "Record",
	"sec_certificate": "Certificate",
	"sec_operations":  "Operations",
	"sec_sessions":    "Bridge sessions",
	"sec_connections": "Connections",
	"sec_identifiers": "CSR identifiers",
	"kv_hostname":     "Hostname",
	"kv_created":      "Created",
	"kv_deleted":      "Deleted",
	"kv_cert_id":      "ID",
	"kv_expires":      "Expires",
	"kv_chain":        "Chain",
	"kv_failure":      "Failure",
	"no_cert":         "No certificate bound.",
	"renew_now":       "Renew now",
	"delete_btn":      "Delete…",
	"no_sessions":     "No live bridge sessions (%d claimed route(s)).",
	"th_session":      "Session",
	"th_routes":       "Routes",
	"th_conns":        "Conns",
	"th_conn":         "Conn",
	"th_visitor":      "Visitor",
	"th_in":           "Bytes in",
	"th_out":          "Bytes out",
	"no_conns":        "No carried connections.",
	"raw_json":        "Raw record JSON",

	// New tunnel / token / delete.
	"new_tunnel_title":     "New tunnel",
	"new_tunnel_intro":     "The server generates a random hostname under *.%s and shows the bearer token once. Custom names are not supported.",
	"label_name_hint":      "Hostname prefix (advisory only — the server picks a random ID)",
	"create_tunnel":        "Create tunnel",
	"err_create_failed":    "creating the tunnel failed; try again",
	"err_hostname_taken":   "the generated hostname was taken; try again",
	"token_title":          "Tunnel created",
	"token_once":           "The bearer token is shown only this once — store it now, it cannot be recovered later (only its hash is kept).",
	"hostname_label":       "Hostname:",
	"token_warning":        "Anyone with this token can attach a bridge and serve traffic on this tunnel.",
	"open_tunnel":          "Open the tunnel's page",
	"delete_confirm_title": "Delete tunnel %s?",
	"delete_warning":       "This soft-deletes %s, closes its live bridges immediately (close 1000 \"deleted\") and releases their routes. Stored records stay for the export.",
	"delete_permanent":     "Delete permanently",
	"cancel":               "Cancel",

	// Jobs.
	"title_jobs":       "Jobs",
	"job_pending":      "pending",
	"job_done":         "done",
	"job_failed":       "failed",
	"job_abandoned":    "abandoned",
	"backlog_limit":    "backlog limit",
	"pending_vs_limit": "pending vs ISSUANCE_BACKLOG_LIMIT",
	"backlogged":       "— BACKLOGGED",
	"off":              "off",
	"th_cert":          "Certificate",
	"th_tunnel":        "Tunnel",
	"th_kind":          "Kind",
	"th_status":        "Status",
	"th_attempts":      "Attempts",
	"th_next_run":      "Next run",
	"th_lease":         "Lease",
	"th_last_error":    "Last error",
	"em_server":        "server",
	"empty_jobs":       "No jobs recorded.",

	// Jobs enrichment (M12).
	"th_domain":         "Domain",
	"jobs_hint":         "The list refreshes itself every few seconds; click a row to expand its full details.",
	"kv_last_attempt":   "Last attempt",
	"job_ca_production": "LE production",
	"job_ca_staging":    "LE staging (test)",
	"job_ca_zerossl":    "ZeroSSL",
	"job_ca_custom":     "custom CA",
	"job_ca_unknown":    "unknown CA",

	// Logs.
	"title_logs":  "Logs",
	"logs_sub":    "(in-memory ring, newest last)",
	"level_label": "Level:",
	"all":         "all",
	"follow":      "follow",
	"th_time":     "Time",
	"th_level":    "Level",
	"th_message":  "Message",
	"empty_logs":  "Nothing recorded yet.",

	// Live monitor.
	"title_live":     "Live monitor",
	"live_sub":       "(1s polling of /live/stats)",
	"card_bridges":   "bridges",
	"legend_conns":   "active connections",
	"legend_rate":    "bytes/s (in + out)",
	"kv_bytes_in":    "Bytes in",
	"kv_bytes_out":   "Bytes out",
	"kv_opened":      "Conns opened",
	"kv_closed":      "Conns closed",
	"kv_reset_io":    "Resets: client_io",
	"kv_reset_stall": "visitor_stall",
	"kv_idle":        "idle",
	"kv_backlog":     "backlog",
	"kv_rate":        "Rate-limited events",
	"kv_jobs":        "Jobs done/failed",

	// Users.
	"title_users":          "Users",
	"th_username":          "Username",
	"th_role":              "Role",
	"create_user":          "Create user",
	"label_pw_hint":        "Password (at least 8 characters)",
	"role_operator":        "operator — manage tunnels, view everything else",
	"role_viewer":          "viewer — read-only",
	"role_admin":           "admin — everything including user management",
	"users_saved":          "User created.",
	"err_pw_short":         "the password must be at least 8 characters",
	"err_pick_role":        "pick a role",
	"err_username_invalid": "the username must be 1-64 characters without spaces",
	"err_delete_self":      "you cannot delete your own account",

	// Login.
	"title_login":    "Sign in",
	"err_login":      "Wrong username or password.",
	"label_username": "Username",
	"label_password": "Password",
	"sign_in":        "Sign in",

	// Setup: account.
	"setup_title":          "Set up opentunnel-go",
	"welcome":              "Welcome to opentunnel-go",
	"welcome_intro":        "This server has no accounts yet. Create the first one — it becomes the administrator, and you can add operator and viewer accounts later.",
	"label_admin_username": "Admin username",
	"label_confirm":        "Repeat the password",
	"create_admin":         "Create the admin account",
	"err_pw_mismatch":      "the passwords do not match",

	// Wizard steps.
	"step_domain": "Domain",
	"step_dns":    "DNS credentials",
	"step_email":  "Email & CA",
	"step_review": "Review",
	"step_done":   "done",

	// Setup: domain.
	"setup_domain_h":     "Server domain",
	"setup_domain_intro": "The public domain clients connect to on :8443.",
	"next_dns":           "Next: DNS credentials",
	"skip_local":         "Skip — keep the local test CA (development only)",
	"err_domain":         "enter the server's public domain",

	// Setup: DNS.
	"setup_dns_h":          "Certificate issuance",
	"setup_dns_intro":      "A real certificate is issued for your domain (%s) through an ACME DNS-01 challenge. Pick your DNS provider and give it the credentials the challenge needs.",
	"label_provider":       "DNS provider",
	"provider_credentials": "%s credentials",
	"next_review":          "Next: review",
	"optional":             "(optional)",
	"err_pick_provider":    "pick a DNS provider",
	"err_fill":             "fill in %s",

	// Credential labels.
	"cred_cf_zone":       "Zone ID",
	"cred_cf_token":      "API token (Zone:DNS:Edit)",
	"cred_dnspod_id":     "Token ID",
	"cred_dnspod_key":    "Token key",
	"cred_aliyun_id":     "AccessKey ID",
	"cred_aliyun_secret": "AccessKey secret",
	"cred_aws_id":        "AccessKey ID",
	"cred_aws_secret":    "Secret access key",
	"cred_aws_token":     "Session token",
	"cred_aws_zone":      "Hosted zone ID",
	"cred_huawei_ak":     "Access key (AK)",
	"cred_huawei_sk":     "Secret key (SK)",
	"cred_huawei_zone":   "Zone ID",
	"cred_hook":          "Hook executable (runs as <hook> create|delete <name> <value>)",

	// Setup: email.
	"setup_email_h":     "ACME contact email",
	"setup_email_intro": "Certificate expiry notices are sent to this address.",
	"label_staging":     "Use the Let's Encrypt test environment (staging — certificates are not trusted by browsers; for debugging)",
	"next_confirm":      "Next: review",
	"err_email":         "enter the ACME contact email",

	// Certificate authority presets (M11).
	"email_ca_h":                 "Email & certificate authority",
	"ca_label":                   "Certificate authority (CA)",
	"ca_le_production":           "Let's Encrypt (production)",
	"ca_le_staging":              "Let's Encrypt (staging — test, untrusted certificates)",
	"ca_gts_production":          "Google Trust Services (production)",
	"ca_gts_staging":             "Google Trust Services (test — untrusted certificates)",
	"ca_sslcom":                  "SSL.com",
	"ca_zerossl":                 "ZeroSSL",
	"ca_custom":                  "Custom ACME directory",
	"ca_zerossl_hint":            "ZeroSSL requires external account binding: generate EAB credentials in the ZeroSSL console (Dashboard → Developers → ACME) and paste the Key ID and HMAC key here. The ACME directory URL is set automatically.",
	"ca_gts_production_hint":     "Google Trust Services requires external account binding: enable Public CAs in your Google Cloud console and create the EAB credentials with gcloud publicca (the output's Key ID and HMAC key go here). The ACME directory URL is set automatically.",
	"ca_gts_staging_hint":        "Google Trust Services' test environment: the certificates are NOT trusted by browsers — for debugging only. EAB is required the same way (gcloud publicca against the test API).",
	"ca_sslcom_hint":             "SSL.com is a paid certificate authority: create the ACME external account binding credentials in your SSL.com account and paste the Key ID and HMAC key here. The ACME directory URL is set automatically.",
	"cred_eab_kid":               "EAB Key ID",
	"cred_eab_hmac":              "EAB HMAC key",
	"cred_acme_url":              "ACME directory URL",
	"cred_configured":            "Already configured — leave empty to keep the current value.",
	"err_pick_ca":                "pick a certificate authority",
	"err_ca_eab":                 "ZeroSSL requires both EAB credentials (Key ID and HMAC key)",
	"err_ca_url":                 "enter the custom ACME directory URL (an https:// URL)",
	"warn_domain_change":         "You are changing the domain. This invalidates every existing tunnel hostname: tunnels live under <random>.<domain>, so all old hostnames — and their DNS records — stop applying. Existing tunnels keep their records but clients must create new tunnels for the new domain.",
	"reconfigure_domain_current": "Current domain: %s. Changing it invalidates all existing tunnel hostnames (see the review step's warning).",

	// Setup: confirm.
	"setup_confirm_h":      "Review & apply",
	"setup_confirm_intro":  "The server writes this to its config file and restarts itself. The first certificate is issued right after.",
	"apply_restart":        "Apply and restart",
	"start_over":           "Start over",
	"sum_domain":           "Domain",
	"sum_issuer":           "Issuer",
	"issuer_acme":          "ACME (Let's Encrypt by default)",
	"sum_dns":              "DNS provider",
	"sum_email":            "ACME email",
	"sum_directory":        "ACME directory",
	"directory_staging":    "Let's Encrypt staging (test)",
	"directory_production": "Let's Encrypt production",
	"set":                  "set",
	"unset":                "(empty)",

	// Progress / status after apply.
	"applying_title":      "Applying configuration…",
	"applying_body":       "The configuration was written to %s. The server is restarting itself now; this page follows the progress automatically.",
	"manual_restart":      "Restart the server process to apply it.",
	"phase_saved":         "Configuration saved",
	"phase_restarting":    "Server restarting",
	"phase_issuing":       "Issuing certificate",
	"phase_ready":         "Certificate issued",
	"phase_failed":        "Issuance failed",
	"expiry_on":           "Expires %s",
	"pending_jobs_n":      "%d job(s) pending",
	"status_sign_in":      "Sign in",
	"setup_status_h":      "Setup status",
	"status_ready_msg":    "The certificate for your domain is issued and ready.",
	"status_renew_auto":   "It is renewed automatically before expiry.",
	"status_issuing_msg":  "The certificate for your domain is being issued. This usually takes a few seconds; the page refreshes itself.",
	"auto_reload":         "This page updates automatically.",
	"setup_log_h":         "Issuance log",
	"setup_log_follow":    "Follow",
	"badge_staging":       "staging (test)",
	"failed_restart_hint": "Issuance gave up. Restart the server container to try again; the cause is in the log below.",
	"next_retry_n":        "next attempt in %s",

	// Forbidden.
	"forbidden_h":    "403 — not allowed",
	"forbidden_body": "Your account's role (%s) does not permit this operation. Ask an administrator if you need more access.",
	"role_unknown":   "unknown",

	// Settings (M11).
	"nav_settings":        "Settings",
	"title_settings":      "Settings",
	"settings_intro":      "The configuration this server is running with. Changes go through the reconfiguration wizard below.",
	"set_certificate":     "Server certificate",
	"set_config_file":     "Config file (config.json)",
	"config_file_on":      "in effect (loaded at startup)",
	"config_file_off":     "not in effect (environment variables only)",
	"issuer_acme_mode":    "ACME (standard issuance)",
	"issuer_local_mode":   "local test CA (insecure, development only)",
	"cert_none":           "no certificate issued yet",
	"cert_status_follow":  "Issuance is in progress — this status updates itself every few seconds.",
	"reissue_btn":         "Reissue the certificate now",
	"reissue_note":        "Orders a fresh certificate for the domain through the ACME job queue. The current certificate keeps serving until the new one is issued — no downtime.",
	"reissue_unavailable": "Reissue needs ISSUER=acme (the local test CA and explicit certificate files have nothing to reissue).",
	"reissue_pending":     "A reissue attempt is running right now — see the jobs page.",
	"reissue_failed":      "The reissue could not be started.",
	"reconfigure_btn":     "Reconfigure the server",
	"reconfigure_note":    "Domain, DNS credentials, certificate authority and ACME email. Writing a new configuration restarts the server.",

	// Backups page.
	"nav_backups":          "Backups",
	"title_backups":        "Backups",
	"backups_intro":        "One-click online backups of the SQLite database (VACUUM INTO — a consistent snapshot, no downtime). Download a snapshot through your browser to take it off the server.",
	"backups_create":       "Create backup",
	"backups_download":     "Download",
	"backups_created":      "Backup created:",
	"backups_failed":       "The backup could not be created.",
	"backups_empty":        "No backups yet.",
	"backups_retention":    "At most the most recent 5 backups are kept — creating a new one deletes the oldest.",
	"backups_restore_note": "To restore, see \"Backups and restore\" in the operations manual (docs/operations.md).",
	"th_backup_file":       "File",
	"th_backup_size":       "Size",

	// Settings: About block and update check.
	"about_h":           "About",
	"settings_config_h": "Configuration",
	"sum_version":       "Version",
	"sum_schema":        "Database schema version",
	"update_check_btn":  "Check for update",
	"update_check_note": "The check is best-effort: it asks GitHub's releases API and fails on offline or restricted networks.",
}

// zhCatalog is the Simplified Chinese catalog. Keys must match
// enCatalog exactly (i18n_test.go enforces it).
var zhCatalog = catalog{
	"brand_sub":         "管理控制台",
	"nav_tunnels":       "隧道",
	"nav_jobs":          "证书任务",
	"nav_logs":          "日志",
	"nav_live":          "实时监控",
	"nav_export":        "导出",
	"nav_users":         "用户",
	"nav_new_tunnel":    "新建隧道",
	"sign_out":          "退出登录",
	"lang_switch":       "English",
	"btn_working":       "处理中…",
	"details":           "详情",
	"delete":            "删除",
	"yes":               "是",
	"badge_online":      "在线",
	"badge_offline":     "离线",
	"badge_deleted":     "已删除",
	"badge_you":         "当前用户",
	"badge_attached":    "已连接",
	"badge_registering": "注册中",
	"back_dashboard":    "返回仪表盘",

	"cert_state_-":         "-",
	"cert_state_ready":     "已就绪",
	"cert_state_issuing":   "签发中",
	"cert_state_challenge": "域名验证",
	"cert_state_renewing":  "续期中",
	"cert_state_failed":    "失败",

	"job_status_pending":   "等待中",
	"job_status_running":   "运行中",
	"job_status_done":      "已完成",
	"job_status_failed":    "失败",
	"job_status_abandoned": "已放弃",

	"title_dashboard": "仪表盘",
	"card_online":     "在线隧道",
	"card_active":     "活跃连接",
	"card_pending":    "待处理任务",
	"card_rate":       "限流事件",
	"th_hostname":     "主机名",
	"th_state":        "状态",
	"th_certificate":  "证书",
	"th_expiry":       "到期时间",
	"th_bridges":      "桥接",
	"th_claimed":      "已认领路由",
	"th_created":      "创建时间",
	"th_last_seen":    "最近连接",
	"th_actions":      "操作",
	"empty_tunnels":   "暂无隧道。",

	"tunnel_title":    "隧道 %s",
	"sec_record":      "记录",
	"sec_certificate": "证书",
	"sec_operations":  "操作",
	"sec_sessions":    "桥接会话",
	"sec_connections": "连接",
	"sec_identifiers": "CSR 标识",
	"kv_hostname":     "主机名",
	"kv_created":      "创建时间",
	"kv_deleted":      "删除时间",
	"kv_cert_id":      "ID",
	"kv_expires":      "到期时间",
	"kv_chain":        "证书链",
	"kv_failure":      "失败原因",
	"no_cert":         "未绑定证书。",
	"renew_now":       "立即续期",
	"delete_btn":      "删除…",
	"no_sessions":     "暂无在线桥接会话（已认领 %d 条路由）。",
	"th_session":      "会话",
	"th_routes":       "路由",
	"th_conns":        "连接数",
	"th_conn":         "连接",
	"th_visitor":      "访问者",
	"th_in":           "入流量",
	"th_out":          "出流量",
	"no_conns":        "暂无转发的连接。",
	"raw_json":        "原始记录 JSON",

	"new_tunnel_title":     "新建隧道",
	"new_tunnel_intro":     "服务器将在 *.%s 下生成随机主机名，并仅显示一次 Bearer Token。不支持自定义名称。",
	"label_name_hint":      "主机名前缀（仅供参考——服务器会随机分配 ID）",
	"create_tunnel":        "创建隧道",
	"err_create_failed":    "创建隧道失败，请重试",
	"err_hostname_taken":   "生成的主机名已被占用，请重试",
	"token_title":          "隧道已创建",
	"token_once":           "Bearer Token 仅显示这一次——请立即保存，之后无法找回（服务器只保留其哈希）。",
	"hostname_label":       "主机名：",
	"token_warning":        "任何持有此 Token 的人都可以连接桥接并通过该隧道转发流量。",
	"open_tunnel":          "打开隧道页面",
	"delete_confirm_title": "删除隧道 %s？",
	"delete_warning":       "将软删除 %s，立即断开其在线桥接（close 1000 \"deleted\"）并释放路由。已存储的记录仍保留用于导出。",
	"delete_permanent":     "永久删除",
	"cancel":               "取消",

	"title_jobs":       "证书任务",
	"job_pending":      "等待中",
	"job_done":         "已完成",
	"job_failed":       "失败",
	"job_abandoned":    "已放弃",
	"backlog_limit":    "积压上限",
	"pending_vs_limit": "待处理数 / ISSUANCE_BACKLOG_LIMIT",
	"backlogged":       "——已积压",
	"off":              "关闭",
	"th_cert":          "证书",
	"th_tunnel":        "隧道",
	"th_kind":          "类型",
	"th_status":        "状态",
	"th_attempts":      "尝试次数",
	"th_next_run":      "下次执行",
	"th_lease":         "租约",
	"th_last_error":    "最近错误",
	"em_server":        "服务器",
	"empty_jobs":       "暂无任务记录。",

	// 证书任务增强（M12）。
	"th_domain":         "域名",
	"jobs_hint":         "任务列表每几秒自动刷新；点击行可展开完整详情。",
	"kv_last_attempt":   "上次尝试",
	"job_ca_production": "LE 生产环境",
	"job_ca_staging":    "LE 测试环境（staging）",
	"job_ca_zerossl":    "ZeroSSL",
	"job_ca_custom":     "自定义 CA",
	"job_ca_unknown":    "CA 未知",

	"title_logs":  "日志",
	"logs_sub":    "（内存环形缓冲，最新在后）",
	"level_label": "级别：",
	"all":         "全部",
	"follow":      "跟随",
	"th_time":     "时间",
	"th_level":    "级别",
	"th_message":  "消息",
	"empty_logs":  "暂无日志。",

	"title_live":     "实时监控",
	"live_sub":       "（每秒轮询 /live/stats）",
	"card_bridges":   "桥接数",
	"legend_conns":   "活跃连接",
	"legend_rate":    "字节/秒（入 + 出）",
	"kv_bytes_in":    "入流量",
	"kv_bytes_out":   "出流量",
	"kv_opened":      "累计建立连接",
	"kv_closed":      "累计关闭连接",
	"kv_reset_io":    "重置: client_io",
	"kv_reset_stall": "visitor_stall",
	"kv_idle":        "空闲",
	"kv_backlog":     "积压",
	"kv_rate":        "限流事件",
	"kv_jobs":        "任务 成功/失败",

	"title_users":          "用户",
	"th_username":          "用户名",
	"th_role":              "角色",
	"create_user":          "创建用户",
	"label_pw_hint":        "密码（至少 8 位）",
	"role_operator":        "operator——管理隧道，可查看其他一切",
	"role_viewer":          "viewer——只读",
	"role_admin":           "admin——全部权限，含用户管理",
	"users_saved":          "用户已创建。",
	"err_pw_short":         "密码至少需要 8 个字符",
	"err_pick_role":        "请选择角色",
	"err_username_invalid": "用户名需为 1-64 个字符且不含空格",
	"err_delete_self":      "不能删除自己的账户",

	"title_login":    "登录",
	"err_login":      "用户名或密码错误。",
	"label_username": "用户名",
	"label_password": "密码",
	"sign_in":        "登录",

	"setup_title":          "初始化 opentunnel-go",
	"welcome":              "欢迎使用 opentunnel-go",
	"welcome_intro":        "本服务器还没有任何账户。请创建第一个账户——它将成为管理员，之后可以再添加 operator 和 viewer 账户。",
	"label_admin_username": "管理员用户名",
	"label_confirm":        "再次输入密码",
	"create_admin":         "创建管理员账户",
	"err_pw_mismatch":      "两次输入的密码不一致",

	"step_domain": "域名",
	"step_dns":    "DNS 凭证",
	"step_email":  "邮箱与 CA",
	"step_review": "确认",
	"step_done":   "已完成",

	"setup_domain_h":     "服务器域名",
	"setup_domain_intro": "客户端通过 :8443 连接的公开域名。",
	"next_dns":           "下一步：DNS 凭证",
	"skip_local":         "跳过——保留本地测试 CA（仅开发用）",
	"err_domain":         "请输入服务器的公开域名",

	"setup_dns_h":          "证书签发",
	"setup_dns_intro":      "将通过 ACME DNS-01 验证为你的域名（%s）签发真实证书。请选择 DNS 服务商并提供验证所需的凭证。",
	"label_provider":       "DNS 服务商",
	"provider_credentials": "%s 凭证",
	"next_review":          "下一步：确认",
	"optional":             "（可选）",
	"err_pick_provider":    "请选择 DNS 服务商",
	"err_fill":             "请填写%s",

	"cred_cf_zone":       "Zone ID",
	"cred_cf_token":      "API Token（Zone:DNS:Edit 权限）",
	"cred_dnspod_id":     "Token ID",
	"cred_dnspod_key":    "Token Key",
	"cred_aliyun_id":     "AccessKey ID",
	"cred_aliyun_secret": "AccessKey Secret",
	"cred_aws_id":        "AccessKey ID",
	"cred_aws_secret":    "Secret Access Key",
	"cred_aws_token":     "会话令牌",
	"cred_aws_zone":      "托管区域 ID",
	"cred_huawei_ak":     "Access Key (AK)",
	"cred_huawei_sk":     "Secret Key (SK)",
	"cred_huawei_zone":   "Zone ID",
	"cred_hook":          "Hook 可执行文件（以 <hook> create|delete <名称> <值> 调用）",

	"setup_email_h":     "ACME 联系邮箱",
	"setup_email_intro": "证书到期提醒将发送到该邮箱。",
	"label_staging":     "使用 Let's Encrypt 测试环境（staging，证书不被浏览器信任，仅用于调试）",
	"next_confirm":      "下一步：确认",
	"err_email":         "请输入 ACME 联系邮箱",

	// 证书签发商预设（M11）。
	"email_ca_h":                 "邮箱与证书签发商",
	"ca_label":                   "证书签发商（CA）",
	"ca_le_production":           "Let's Encrypt（生产环境）",
	"ca_le_staging":              "Let's Encrypt（staging——测试，证书不受信任）",
	"ca_gts_production":          "Google Trust Services（生产环境）",
	"ca_gts_staging":             "Google Trust Services（测试——证书不受信任）",
	"ca_sslcom":                  "SSL.com",
	"ca_zerossl":                 "ZeroSSL",
	"ca_custom":                  "自定义 ACME directory",
	"ca_zerossl_hint":            "ZeroSSL 需要外部账号绑定（EAB）：先在 ZeroSSL 控制台（Dashboard → Developers → ACME）生成 EAB 凭据，然后粘贴 Key ID 与 HMAC Key。ACME directory 地址会自动设置。",
	"ca_gts_production_hint":     "Google Trust Services 需要外部账号绑定（EAB）：在 Google Cloud 控制台启用 Public CA，然后用 gcloud publicca 生成 EAB 凭据（输出的 Key ID 与 HMAC Key 填在这里）。ACME directory 地址会自动设置。",
	"ca_gts_staging_hint":        "Google Trust Services 测试环境：证书不受浏览器信任——仅用于调试。同样需要 EAB（对测试 API 使用 gcloud publicca）。",
	"ca_sslcom_hint":             "SSL.com 是付费证书签发商：在 SSL.com 账户中创建 ACME 外部账号绑定（EAB）凭据，然后粘贴 Key ID 与 HMAC Key。ACME directory 地址会自动设置。",
	"cred_eab_kid":               "EAB Key ID",
	"cred_eab_hmac":              "EAB HMAC Key",
	"cred_acme_url":              "ACME directory 地址",
	"cred_configured":            "已配置——留空则保持当前值不变。",
	"err_pick_ca":                "请选择证书签发商",
	"err_ca_eab":                 "ZeroSSL 需要同时填写两项 EAB 凭据（Key ID 与 HMAC Key）",
	"err_ca_url":                 "请填写自定义 ACME directory 地址（https:// 开头）",
	"warn_domain_change":         "你正在更改域名。这将使所有现有隧道主机名失效：隧道位于 <随机>.<域名> 下，旧主机名及其 DNS 记录将不再适用。现有隧道的记录保留，但客户端需要在新域名下创建新隧道。",
	"reconfigure_domain_current": "当前域名：%s。更改它会使所有现有隧道主机名失效（见确认页警告）。",

	"setup_confirm_h":      "确认并应用",
	"setup_confirm_intro":  "服务器将把以上配置写入配置文件并自动重启，随后立即签发第一张证书。",
	"apply_restart":        "应用并重启",
	"start_over":           "重新开始",
	"sum_domain":           "域名",
	"sum_issuer":           "签发方",
	"issuer_acme":          "ACME（默认 Let's Encrypt）",
	"sum_dns":              "DNS 服务商",
	"sum_email":            "ACME 邮箱",
	"sum_directory":        "ACME 环境",
	"directory_staging":    "Let's Encrypt 测试环境（staging）",
	"directory_production": "Let's Encrypt 生产环境",
	"set":                  "已设置",
	"unset":                "（空）",

	"applying_title":      "正在应用配置…",
	"applying_body":       "配置已写入 %s，服务器正在重启；本页面会自动跟踪进度。",
	"manual_restart":      "请手动重启服务器进程以使配置生效。",
	"phase_saved":         "配置已保存",
	"phase_restarting":    "服务重启中",
	"phase_issuing":       "正在申请证书",
	"phase_ready":         "证书已签发",
	"phase_failed":        "签发失败",
	"expiry_on":           "到期时间：%s",
	"pending_jobs_n":      "%d 个任务待处理",
	"status_sign_in":      "登录",
	"setup_status_h":      "初始化状态",
	"status_ready_msg":    "域名证书已签发并就绪。",
	"status_renew_auto":   "证书将在到期前自动续期。",
	"status_issuing_msg":  "正在为你的域名签发证书，通常只需几秒；页面会自动刷新。",
	"auto_reload":         "本页面自动更新。",
	"setup_log_h":         "签发日志",
	"setup_log_follow":    "跟随滚动",
	"badge_staging":       "测试环境",
	"failed_restart_hint": "签发已放弃。请重启服务器容器重试，原因见下方日志。",
	"next_retry_n":        "%s后重试",

	"forbidden_h":    "403——没有权限",
	"forbidden_body": "当前账户角色（%s）无权执行此操作。如需更高权限请联系管理员。",
	"role_unknown":   "未知",

	// Settings（M11）。
	"nav_settings":        "设置",
	"title_settings":      "服务器设置",
	"settings_intro":      "当前服务器生效的配置。修改请使用下方的重新配置向导。",
	"set_certificate":     "服务器证书",
	"set_config_file":     "配置文件（config.json）",
	"config_file_on":      "已生效（启动时加载）",
	"config_file_off":     "未生效（仅环境变量）",
	"issuer_acme_mode":    "ACME（标准签发）",
	"issuer_local_mode":   "本地测试 CA（不安全，仅开发用）",
	"cert_none":           "尚未签发证书",
	"cert_status_follow":  "签发正在进行中——此状态每几秒自动更新。",
	"reissue_btn":         "立即重签证书",
	"reissue_note":        "通过 ACME 任务队列为域名重新签发一张证书。重签期间旧证书继续提供服务，签发完成后无缝切换，服务不中断。",
	"reissue_unavailable": "重签需要 ISSUER=acme（本地测试 CA 与显式证书文件方式没有可重签的任务）。",
	"reissue_pending":     "已有一次重签任务正在执行——请查看证书任务页。",
	"reissue_failed":      "重签任务未能开始。",
	"reconfigure_btn":     "重新配置服务器",
	"reconfigure_note":    "域名、DNS 凭证、证书签发商（CA）与 ACME 邮箱。写入新配置后服务器会自动重启。",

	// 备份页。
	"nav_backups":          "备份",
	"title_backups":        "备份",
	"backups_intro":        "一键在线备份 SQLite 数据库（VACUUM INTO——一致性快照，不中断服务）。可通过浏览器下载快照，将其带离服务器。",
	"backups_create":       "创建备份",
	"backups_download":     "下载",
	"backups_created":      "备份已创建：",
	"backups_failed":       "备份创建失败。",
	"backups_empty":        "暂无备份。",
	"backups_retention":    "最多保留最近 5 份备份——创建新备份时会自动删除最旧的一份。",
	"backups_restore_note": "恢复步骤见运维手册的「备份与恢复」（docs/operations.md）。",
	"th_backup_file":       "文件",
	"th_backup_size":       "大小",

	// 设置页：关于块与更新检查。
	"about_h":           "关于",
	"settings_config_h": "配置",
	"sum_version":       "版本",
	"sum_schema":        "数据库 schema 版本",
	"update_check_btn":  "检查新版本",
	"update_check_note": "检查是尽力而为：它会请求 GitHub 的 releases API，离线或受限网络下会失败。",
}

// jsKeys are the catalog keys the page scripts need on every page
// (toasts, loading text, confirmations, progress phases). They are
// handed to the scripts as window.ADMIN_I18N.
var jsKeys = []string{
	"btn_working", "details", "cancel", "status_sign_in",
	"js_copy", "js_copied", "js_confirm_delete_user", "js_saved", "js_failed",
	"js_renew_ok", "js_renew_err", "js_reconnecting", "js_setup_refresh",
	"phase_saved", "phase_restarting", "phase_issuing", "phase_ready",
	"phase_failed", "th_last_error", "expiry_on", "retry",
	"failed_restart_hint", "next_retry_n", "badge_staging", "js_reissue_ok", "js_reissue_forced",
	"js_rel_now", "js_rel_ago", "js_rel_in", "js_rel_s", "js_rel_m", "js_rel_h", "js_rel_d",
	"js_up_to_date", "js_update_available", "js_update_check_failed",
}

// extraJsEn / extraJsZh are the JS-only strings (not needed
// server-side). They are merged into the catalogs at init so the
// parity test and the lookups see one key set.
var (
	extraJsEn = catalog{
		"js_copy":                "Copy",
		"js_copied":              "Copied!",
		"js_confirm_delete_user": "Delete user %s?",
		"js_saved":               "Saved.",
		"js_failed":              "Operation failed.",
		"js_renew_ok":            "Renewal started.",
		"js_renew_err":           "Renewal failed.",
		"js_reconnecting":        "Connection lost — retrying…",
		"js_setup_refresh":       "The status is no longer available — please refresh the page.",
		"js_reissue_ok":          "Reissue started.",
		"js_reissue_forced":      "Forced retry started — the waiting job runs now.",
		"next_retry_n":           "next attempt in %s",
		"retry":                  "Retry",
		"js_rel_now":             "just now",
		"js_rel_ago":             "%s ago",
		"js_rel_in":              "in %s",
		"js_rel_s":               "%ss",
		"js_rel_m":               "%sm",
		"js_rel_h":               "%sh",
		"js_rel_d":               "%sd",
		"js_up_to_date":          "Up to date.",
		"js_update_available":    "New version %s available",
		"js_update_check_failed": "Update check failed (offline or rate-limited).",
	}
	extraJsZh = catalog{
		"js_copy":                "复制",
		"js_copied":              "已复制！",
		"js_confirm_delete_user": "确认删除用户 %s？",
		"js_saved":               "操作成功。",
		"js_failed":              "操作失败。",
		"js_renew_ok":            "续期已开始。",
		"js_renew_err":           "续期失败。",
		"js_reconnecting":        "连接中断——正在重试…",
		"js_setup_refresh":       "状态已不可用——请刷新页面。",
		"js_reissue_ok":          "重签已开始。",
		"js_reissue_forced":      "已强制立即重试——等待中的任务马上执行。",
		"next_retry_n":           "%s后重试",
		"retry":                  "重试",
		"js_rel_now":             "刚刚",
		"js_rel_ago":             "%s前",
		"js_rel_in":              "%s后",
		"js_rel_s":               "%s秒",
		"js_rel_m":               "%s分钟",
		"js_rel_h":               "%s小时",
		"js_rel_d":               "%s天",
		"js_up_to_date":          "已是最新版本。",
		"js_update_available":    "发现新版本 %s",
		"js_update_check_failed": "检查失败（离线或请求受限）。",
	}
)

func init() {
	for k, v := range extraJsEn {
		enCatalog[k] = v
	}
	for k, v := range extraJsZh {
		zhCatalog[k] = v
	}
}

// missing marks a lookup the catalogs do not cover (tests assert no
// page renders one).
const missing = "⚠"

// catalogFor returns the catalog for a language code, English for an
// unknown one.
func catalogFor(lang string) catalog {
	if lang == LangZh {
		return zhCatalog
	}
	return enCatalog
}

// translate looks a key up in the language's catalog (English
// fallback), formatting it with args when given. Unknown keys are
// visible as the ⚠-prefixed key so gaps cannot pass unnoticed.
func translate(lang, key string, args ...any) string {
	c := catalogFor(lang)
	text, ok := c[key]
	if !ok {
		text, ok = enCatalog[key]
		if !ok {
			return missing + key
		}
	}
	if len(args) == 0 {
		return text
	}
	return fmt.Sprintf(text, args...)
}

// langFromRequest reads the viewer's language preference (cookie;
// default zh-CN).
func langFromRequest(r *http.Request) string {
	if r == nil {
		return defaultLang
	}
	if c, err := r.Cookie(langCookie); err == nil {
		if c.Value == LangZh || c.Value == LangEn {
			return c.Value
		}
	}
	return defaultLang
}

// tr translates for the request's language.
func (s *Server) tr(r *http.Request, key string, args ...any) string {
	return translate(langFromRequest(r), key, args...)
}

// trSafe translates a key that comes from outside the server (query
// parameters): an unknown key yields "" instead of a marked string.
func (s *Server) trSafe(r *http.Request, key string, args ...any) string {
	if _, ok := enCatalog[key]; !ok {
		return ""
	}
	return s.tr(r, key, args...)
}

// jsI18N builds the script-side string table for a language.
func jsI18N(lang string) map[string]string {
	c := catalogFor(lang)
	out := make(map[string]string, len(jsKeys))
	for _, k := range jsKeys {
		v, ok := c[k]
		if !ok {
			v = enCatalog[k]
		}
		out[k] = v
	}
	return out
}

// handleLang is GET /lang/{code}: store the language preference and
// go back where the visitor came from (?back=/path, "/" default).
func (s *Server) handleLang(w http.ResponseWriter, r *http.Request) {
	code := r.PathValue("code")
	if code != LangZh && code != LangEn {
		code = defaultLang
	}
	http.SetCookie(w, &http.Cookie{
		Name:     langCookie,
		Value:    code,
		Path:     "/",
		MaxAge:   3600 * 24 * 365,
		SameSite: http.SameSiteLaxMode,
	})
	back := r.URL.Query().Get("back")
	if !strings.HasPrefix(back, "/") || strings.HasPrefix(back, "//") {
		back = "/"
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}

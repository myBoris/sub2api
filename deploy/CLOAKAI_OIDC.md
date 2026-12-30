# CloakAI 委托登录

## 在 CloakAI Server 登记

1. 部署 Sub2API 时保留固定的 `TOTP_ENCRYPTION_KEY`（64 位十六进制）。新节点无需配置 Keycloak 客户端 ID 或挂载委托密钥。登记前委托入口拒绝登录。
2. 在 CloakAI Server 的服务节点页添加节点，填写固定 HTTPS 地址或受 WireGuard 保护的私网地址，并提供管理员凭证。受限管理密钥需要 `settings.cloakai.bind` 才能首次绑定，需要 `users.read` 才能同步用户。自动开户另需 `users.create` 和 `users.oidc.bind_created`。
3. Server 通过 `GET /api/v1/admin/settings/cloakai-delegate` 核对签发者和绑定状态，在 Keycloak 创建专属客户端、受众和授权组，再通过同一路径的 `PUT` 写入节点凭证。节点用 AES-GCM 加密保存到现有 settings 表。相同凭证可以重试，已有绑定禁止覆盖。接口不返回密钥。绑定立即生效，不改变普通登录和浏览器 OIDC 配置。

委托登录只读取数据库。升级旧节点前备份配置并核对原 Keycloak 客户端 ID 和 Server 路由键。升级后在 Server 运行一次 `migrate-oidc-node`，沿用原客户端和密钥。迁移完成前该节点暂时不能委托登录。核实旧用户登录成功后可移除 `CLOAKAI_DELEGATE_CLIENT_ID` 及 `/run/secrets/cloakai-delegate` 挂载。已完成动态绑定的节点无需迁移。保留数据库和加密密钥，禁止记录管理请求体和令牌。

## 委托校验

CloakAI Server 发送由 `https://auth.cloakai.cc/realms/cloakai` 颁发的 Bearer 访问令牌。节点检查签名、有效期、唯一受众和调用方 `cloakai-server`，再通过 Keycloak 内省确认令牌有效。仅允许已绑定对应签发者及主体的活跃普通用户，不允许管理员和启用本地 TOTP 的用户。接口不自动注册或按邮箱关联用户。成功时返回独立会话的访问令牌和刷新令牌，请勿记录响应内容。

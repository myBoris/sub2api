# CloakAI 委托登录

通用镜像内置 `POST /api/v1/auth/oidc/delegate`，无需额外的 Go overlay。未挂载密钥时，委托请求会被拒绝。普通登录、二次验证和浏览器 OIDC 配置保持独立。

在原有 Compose 服务中合并以下配置，保留已有环境变量和数据卷。每台节点使用自己在 Keycloak 中的客户端 ID 和对应密钥。示例中的文件只包含密钥，须允许容器 UID 1000 读取，禁止提交到仓库。

```yaml
services:
  sub2api:
    environment:
      CLOAKAI_DELEGATE_CLIENT_ID: sub2api-01
    volumes:
      - ./secrets/delegate:/run/secrets/cloakai-delegate:ro
```

兼容既有 002 部署，未设置客户端 ID 时使用 `sub2api-04`。不要跨节点复用密钥。删除挂载并重建容器即可停用委托。

CloakAI Server 发送由 `https://auth.cloakai.cc/realms/cloakai` 颁发的 Bearer 访问令牌。节点检查签名、有效期、唯一受众和调用方 `cloakai-server`，再通过 Keycloak 内省确认令牌有效。仅允许已绑定对应签发者及主体的活跃普通用户，不允许管理员和启用本地 TOTP 的用户。接口不自动注册或按邮箱关联用户。成功时返回独立会话的访问令牌和刷新令牌，请勿记录响应内容。

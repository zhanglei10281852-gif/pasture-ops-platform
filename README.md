# Pasture Operations Platform

Pasture Operations Platform 是面向奶牛牧场生产团队的 Go 后端，统一管理牧群容量、牛只生命周期、泌乳、饲喂、挤奶、健康处置、隔离资源和持久化后台作业。系统使用 SQLite 关系数据库、版本化 migration、跨实体事务、乐观并发控制、服务端可撤销会话和角色授权。

## 环境要求

- Go 1.24.0 或兼容的更高版本
- Docker 24 或更高版本

## 本地运行

```bash
cp .env.example .env
go run ./cmd/server
```

默认监听 `:8080`。首次启动创建 `manager` 和 `veterinarian` 两个账号，密码来自 `PASTURE_SEED_ADMIN_PASSWORD`；部署时必须覆盖示例密码。

## 质量检查

```bash
go test ./... -count=1
go test -race ./... -count=1
go vet ./...
go build ./...
```

存活和就绪端点分别为 `GET /healthz` 与 `GET /readyz`，就绪检查会实际探测数据库连接。

## Docker

```bash
docker build -t pasture-ops-platform .
docker run --rm -p 8080:8080 \
  -e PASTURE_SEED_ADMIN_PASSWORD=replace-with-a-secure-password \
  pasture-ops-platform
```

容器将 SQLite 数据库保存在 `/data/pasture.db`，可挂载 `/data` 保存状态。

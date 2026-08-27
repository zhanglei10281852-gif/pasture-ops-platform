# BENZHI_README

Pasture Operations Platform 是一个面向奶牛牧场生产团队的 Go 后端服务，统一管理牧群容量、牛只生命周期、泌乳、饲喂、挤奶、健康处置、隔离资源、审计记录和持久化后台作业。

## 环境要求

- Go 1.24.0，module 为 `github.com/zhanglei10281852-gif/pasture-ops-platform`
- Docker 24 或更高版本
- 服务使用内嵌 migration 的 SQLite 数据库，无需外部数据库进程

## 标准构建、运行和测试命令

在仓库根目录执行：

```bash
# 编译
GOTOOLCHAIN=local go build ./...

# 启动
PASTURE_SEED_ADMIN_PASSWORD=replace-with-a-secure-password GOTOOLCHAIN=local go run ./cmd/server

# 测试
GOTOOLCHAIN=local go test ./... -count=1
GOTOOLCHAIN=local go test -race ./... -count=1
GOTOOLCHAIN=local go vet ./...
```

服务默认监听 `:8080`，数据文件默认为 `./pasture.db`；存活和就绪端点分别为 `GET /healthz` 与 `GET /readyz`。

## Docker 构建和进入容器

评测镜像保留完整 Go 工具链并默认进入 Bash：

```bash
chmod +x build_benzhi_docker.sh
./build_benzhi_docker.sh pasture-ops-benzhi-amd64 linux/amd64
./build_benzhi_docker.sh pasture-ops-benzhi-arm64 linux/arm64
docker run -it pasture-ops-benzhi-amd64:latest
docker run -it --platform linux/arm64 pasture-ops-benzhi-arm64:latest
```

生产镜像以 `./cmd/server` 构建出的服务为默认入口，数据库保存在 `/data/pasture.db`：

```bash
docker build --platform linux/amd64 -t pasture-ops-platform:amd64 .
docker run --rm -p 8080:8080 -e PASTURE_SEED_ADMIN_PASSWORD=replace-with-a-secure-password pasture-ops-platform:amd64
```

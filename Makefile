.PHONY: init up up-local down logs rebuild backup-db check test lint

check: lint test

lint:
	cd apps/api && test -z "$$(gofmt -l .)" && go vet ./...
	cd apps/web && npm run lint && npm run typecheck
	bash -n install.sh scripts/init-env.sh

test:
	cd apps/api && go test -race ./...
	cd apps/web && npm test

init:
	bash scripts/init-env.sh

up:
	docker compose --env-file .env -f deploy/docker-compose.yml up -d --build

up-local:
	docker compose --env-file .env -f deploy/docker-compose.yml -f deploy/docker-compose.local.yml up -d --build

down:
	docker compose --env-file .env -f deploy/docker-compose.yml down

logs:
	docker compose --env-file .env -f deploy/docker-compose.yml logs -f --tail=100

rebuild:
	docker compose --env-file .env -f deploy/docker-compose.yml build --no-cache && $(MAKE) up

backup-db:
	mkdir -p backups
	# 库名/用户名从容器内的环境变量取（compose 已按 .env 注入），不能用宿主机
	# shell 的 ${POSTGRES_USER:-lumina}：宿主机通常没设这两个变量，自定义库名时
	# 会备错库。
	docker compose --env-file .env -f deploy/docker-compose.yml exec -T postgres sh -c 'pg_dump -U "$$POSTGRES_USER" "$$POSTGRES_DB"' > backups/lumina_$$(date +%Y%m%d_%H%M%S).sql

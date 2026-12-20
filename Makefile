DB_URL ?= postgres://postgres:SuperAdmin@localhost:54321/zolomart?sslmode=disable&options=-c%20lock_timeout%3D2s%20-c%20statement_timeout%3D60s

test:
	go test -v ./...

chaos:
	./scripts/chaos.sh

migrate-under-load: 
	command -v migrate >/dev/null || go install -tags 'postgres' github.com/golang-migrate/migrate/v4/cmd/migrate@latest
	migrate -path migrations -database "$(DB_URL)" up
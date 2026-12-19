package config

import "testing"

func TestPostgresDSN(t *testing.T) {
	tests := []struct {
		name string
		p    Postgres
		want string
	}{
		{
			name: "user and password",
			p: Postgres{
				Host:     "127.0.0.1",
				Port:     "5432",
				Database: "lgw",
				Username: "lgw",
				Password: "secret",
				SSLMode:  "disable",
			},
			want: "postgres://lgw:secret@127.0.0.1:5432/lgw?sslmode=disable",
		},
		{
			name: "user only",
			p: Postgres{
				Host:     "127.0.0.1",
				Port:     "5432",
				Database: "lgw",
				Username: "lgw",
			},
			want: "postgres://lgw@127.0.0.1:5432/lgw?sslmode=disable",
		},
		{
			name: "defaults host port ssl",
			p: Postgres{
				Database: "lgw",
			},
			want: "postgres://127.0.0.1:5432/lgw?sslmode=disable",
		},
		{
			name: "password is url-encoded",
			p: Postgres{
				Host:     "db.internal",
				Port:     "5432",
				Database: "lgw",
				Username: "lgw",
				Password: "p@ss/word",
				SSLMode:  "require",
			},
			want: "postgres://lgw:p%40ss%2Fword@db.internal:5432/lgw?sslmode=require",
		},
		{
			name: "connect timeout in seconds",
			p: Postgres{
				Host:             "127.0.0.1",
				Port:             "5432",
				Database:         "lgw",
				ConnectTimeoutMs: 5000,
			},
			want: "postgres://127.0.0.1:5432/lgw?connect_timeout=5&sslmode=disable",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.p.DSN()
			if got != tt.want {
				t.Fatalf("DSN() = %q, want %q", got, tt.want)
			}
		})
	}
}

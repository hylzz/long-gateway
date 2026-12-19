package config

import "testing"

func TestMongoURI(t *testing.T) {
	tests := []struct {
		name string
		m    Mongo
		want string
	}{
		{
			name: "single host with auth source",
			m: Mongo{
				Database:   "lgw",
				AuthSource: "admin",
				Hosts:      []*MongoHost{{Host: "127.0.0.1", Port: "27017"}},
			},
			want: "mongodb://127.0.0.1:27017/lgw?authSource=admin",
		},
		{
			name: "no auth source",
			m: Mongo{
				Database: "lgw",
				Hosts:    []*MongoHost{{Host: "127.0.0.1", Port: "27017"}},
			},
			want: "mongodb://127.0.0.1:27017/lgw",
		},
		{
			name: "no hosts falls back to default",
			m: Mongo{
				Database: "lgw",
			},
			want: "mongodb://127.0.0.1:27017/lgw",
		},
		{
			name: "multiple hosts",
			m: Mongo{
				Database: "lgw",
				Hosts: []*MongoHost{
					{Host: "h1", Port: "27017"},
					{Host: "h2", Port: "27017"},
				},
			},
			want: "mongodb://h1:27017,h2:27017/lgw",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.m.URI(); got != tt.want {
				t.Fatalf("URI(): got %q, want %q", got, tt.want)
			}
		})
	}
}

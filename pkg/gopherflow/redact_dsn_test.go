package gopherflow

import "testing"

func TestRedactDSN(t *testing.T) {
	tests := []struct {
		name string
		dsn  string
		want string
	}{
		{
			name: "postgres password is masked",
			dsn:  "postgres://gopherflow:secret@postgres:5432/gopherflow?sslmode=disable",
			want: "postgres://gopherflow:xxxxx@postgres:5432/gopherflow?sslmode=disable",
		},
		{
			name: "mysql tcp() address is masked",
			dsn:  "mysql://root:secret@tcp(localhost:3306)/gflow?parseTime=true",
			want: "mysql://root:xxxxx@tcp(localhost:3306)/gflow?parseTime=true",
		},
		{
			name: "password containing @ and / is masked whole",
			dsn:  "postgres://u:p@ss/w0rd@db:5432/x",
			want: "postgres://u:xxxxx@db:5432/x",
		},
		{
			name: "@ in the query string is not mistaken for userinfo",
			dsn:  "postgres://u:secret@db/x?application_name=a@b",
			want: "postgres://u:xxxxx@db/x?application_name=a@b",
		},
		{
			name: "user without password is unchanged",
			dsn:  "postgres://u@db:5432/x",
			want: "postgres://u@db:5432/x",
		},
		{
			name: "no userinfo is unchanged",
			dsn:  "postgres://db:5432/x",
			want: "postgres://db:5432/x",
		},
		{
			name: "not a URL is unchanged",
			dsn:  "host=db user=u",
			want: "host=db user=u",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := redactDSN(tt.dsn); got != tt.want {
				t.Errorf("redactDSN(%q) = %q, want %q", tt.dsn, got, tt.want)
			}
		})
	}
}

package main

import (
	"reflect"
	"testing"
)

func TestParseArgs(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		want    cmdArgs
		wantErr bool
	}{
		{"down with N", []string{"-db", "public", "down", "2"}, cmdArgs{db: "public", cmd: "down", steps: 2}, false},
		{"up defaults to all", []string{"up"}, cmdArgs{db: "all", cmd: "up"}, false},
		{"version private", []string{"-db", "private", "version"}, cmdArgs{db: "private", cmd: "version"}, false},
		{"admin grant", []string{"admin", "grant", "a@b.c"}, cmdArgs{db: "all", cmd: "admin", adminAction: "grant", email: "a@b.c"}, false},
		{"admin revoke", []string{"admin", "revoke", "a@b.c"}, cmdArgs{db: "all", cmd: "admin", adminAction: "revoke", email: "a@b.c"}, false},
		{"down without N", []string{"down"}, cmdArgs{}, true},
		{"down non-numeric", []string{"down", "x"}, cmdArgs{}, true},
		{"down zero", []string{"down", "0"}, cmdArgs{}, true},
		{"bad db", []string{"-db", "other", "up"}, cmdArgs{}, true},
		{"no command", nil, cmdArgs{}, true},
		{"unknown command", []string{"sideways"}, cmdArgs{}, true},
		{"admin without email", []string{"admin", "grant"}, cmdArgs{}, true},
		{"admin bad action", []string{"admin", "promote", "a@b.c"}, cmdArgs{}, true},
		{"up extra arg", []string{"up", "1"}, cmdArgs{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseArgs(tt.args)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if !tt.wantErr && !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

// Package migrations embeds the golang-migrate SQL files for both databases.
package migrations

import "embed"

// Public holds the migrations of the public (application data) database.
//
//go:embed public/*.sql
var Public embed.FS

// Private holds the migrations of the private (credentials) database.
//
//go:embed private/*.sql
var Private embed.FS

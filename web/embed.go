// Собранный клиент, вшитый в бинарь: dist создаёт Vite, в репозитории лежит только заглушка каталога.
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// FS отдаёт корень сборки клиента.
func FS() (fs.FS, error) { return fs.Sub(dist, "dist") }

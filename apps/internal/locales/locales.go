// Package locales has the texts of the clients, a catalog per language. The functions that say them are generated into catalog_gen.go, which is not in Git. `make catalog` writes it, and so do nsgo dev, build and test.
package locales

//go:generate go tool nsgo i18n ../../ade

// When Catalog is undefined, catalog_gen.go is missing: run `make catalog`.
var _ = Catalog

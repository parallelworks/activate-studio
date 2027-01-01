//go:build !race

package index

// raceBuild is whether the tests are built with the race detector, as in
// go-race, which runs on main.
const raceBuild = false

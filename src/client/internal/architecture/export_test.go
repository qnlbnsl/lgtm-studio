package architecture

import "testing"

// ShopFixture gives the fixture application to the tests outside the package.
func ShopFixture(t testing.TB) string { return shopFixture(t) }

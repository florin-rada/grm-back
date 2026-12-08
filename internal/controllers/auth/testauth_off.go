//go:build !testauth

package auth

import "github.com/gin-gonic/gin"

// registerTestRoutes is a no-op: the test login route exists only in builds
// with the testauth tag.
func registerTestRoutes(*gin.RouterGroup) {}

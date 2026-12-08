package login

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/florin-rada/grm-back/internal/models/keycloak"

	"github.com/gin-contrib/sessions"
	//_ "github.com/gin-contrib/sessions/gorm"
	"github.com/gin-gonic/gin"
)

type AuthData struct {
	Username string `header:"username" json:"username"`
	Password string `header:"password" json:"password"`
}

type AccessToken struct {
	AccessToken string `header:"Private-Token"`
}

// Temporary seams over the Keycloak calls so the middleware can be tested
// without a live Keycloak. Phase 03 deletes this file.
var (
	validateToken = keycloak.ValidateToken
	refreshToken  = keycloak.RefreshToken
	getUserInfo   = keycloak.GetUserInfo
)

// This checks the token received from the app
func CheckLoginMidleware() gin.HandlerFunc {
	return func(next *gin.Context) {
		sess := sessions.Default(next)
		accessTokenI := sess.Get("access_token")
		if accessTokenI == nil {
			next.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"error": "No token available",
			})
			return
		}
		accessToken := accessTokenI.(string)
		/* tokenStruct := &AccessToken{}
		err := next.ShouldBindHeader(&tokenStruct)
		if err != nil {
			next.JSON(500, gin.H{
				"error": "Error parsing header",
			})
			next.Abort()
			return
		} */
		err := validateToken(accessToken)
		if err != nil && !errors.Is(err, keycloak.ErrExpiredToken) {
			next.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"error": err.Error(),
			})
			return
		} else if errors.Is(err, keycloak.ErrExpiredToken) {
			refreshTokenI := sess.Get("refresh_token")
			if refreshTokenI == nil {
				next.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
					"error": "No token available",
				})
				return
			}
			jwt, err := refreshToken(refreshTokenI.(string))
			if err != nil {
				next.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
					"error": err.Error(),
				})
				return
			}
			accessToken = jwt.AccessToken
			sess.Set("access_token", jwt.AccessToken)
			sess.Set("refresh_token", jwt.RefreshToken)
			sess.Save()
		}
		ui, err := getUserInfo(accessToken)
		if err != nil {
			next.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"error": err.Error(),
			})
			return
		}
		//next.Set("user_git_token", "asdg12398as971982jckalsuyu182")
		//next.Set("user_info", ui)
		next.Set("user_id", *ui.Sub)
		next.Set("username", *ui.PreferredUsername)
		next.Set("email", *ui.Email)
		next.Next()
	}
}

func ValidateLogin(ctx *gin.Context) {
	fmt.Printf("Trying to login")
	authArgs := AuthData{}
	err := ctx.BindJSON(&authArgs)
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{
			"error": err.Error(),
		})
		return
	}
	fmt.Printf("We have arguments: %+v", authArgs)
	accessToken, err := keycloak.LoginUser(authArgs.Username, authArgs.Password)
	if err != nil {
		fmt.Printf("We have unauthorized status, error: %s", err.Error())
		ctx.JSON(http.StatusUnauthorized, gin.H{
			"error": err.Error(),
		})
		return
	}
	fmt.Printf("We have valid credentials and received access token: %+v", &accessToken)
	session := sessions.Default(ctx)
	session.Set("access_token", accessToken.AccessToken)
	session.Set("refresh_token", accessToken.RefreshToken)
	session.Save()
	ctx.JSON(http.StatusOK, gin.H{
		"error":         "",
		"access_token":  accessToken.AccessToken,
		"refresh_token": accessToken.RefreshToken,
		"expires_in":    accessToken.ExpiresIn,
	})
}

/* func CheckLoginMidleware() gin.HandlerFunc {
	return func(next *gin.Context) {

		next.Next()
		return
	}
} */

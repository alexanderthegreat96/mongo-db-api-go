package api

import (
	"crypto/sha256"
	"crypto/subtle"
	"log"
	"net/http"

	"github.com/alexanderthegreat96/mongo-db-api-go/apikeys"
	"github.com/gin-gonic/gin"
)

// accessMiddleware checks the X-Api-Key header and applies the rate limit.
//
// With requireKey a request needs masterKey (API_KEY) or one of the stored
// keys. The limit counts per key. Requests without a valid key count per
// address, which also slows down attempts to guess one.
func accessMiddleware(requireKey bool, masterKey string, store *apikeys.Store, limiter *rateLimiter) gin.HandlerFunc {
	return func(c *gin.Context) {
		address := "ip:" + c.ClientIP()

		if !requireKey {
			if limiter.check(c, address) {
				c.Next()
			}
			return
		}

		key := c.GetHeader("X-Api-Key")
		if key == "" {
			if limiter.check(c, address) {
				c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"status": false, "error": "API key is missing from headers"})
			}
			return
		}

		name, valid := "", masterKey != "" && equal(key, masterKey)
		if !valid {
			var err error
			if name, valid, err = store.Lookup(key); err != nil {
				log.Printf("Unable to read the API keys: %s", err)
				c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"status": false, "error": "Unable to verify the API key"})
				return
			}
		}
		if !valid {
			if limiter.check(c, address) {
				c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"status": false, "error": "Invalid API key"})
			}
			return
		}

		// stored names are never empty, so the master key has its own bucket
		if limiter.check(c, "key:"+name) {
			c.Next()
		}
	}
}

// equal compares without revealing through timing how much matched.
func equal(a, b string) bool {
	hashA, hashB := sha256.Sum256([]byte(a)), sha256.Sum256([]byte(b))
	return subtle.ConstantTimeCompare(hashA[:], hashB[:]) == 1
}

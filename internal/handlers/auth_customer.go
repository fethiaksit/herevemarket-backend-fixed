package handlers

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/go-playground/validator/v10"
	"github.com/golang-jwt/jwt/v5"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"golang.org/x/crypto/bcrypt"

	"backend/internal/config"
	"backend/internal/models"
)

const (
	refreshCookieName      = "refresh_token"
	MinNewPasswordLength   = 8
	MaxBcryptPasswordBytes = 72
)

type RegisterRequest struct {
	FirstName string `json:"firstName" binding:"required"`
	LastName  string `json:"lastName" binding:"required"`
	Email     string `json:"email" binding:"required"`
	Password  string `json:"password" binding:"required"`
	Phone     string `json:"phone"`
}

type RegisterUserRequest struct {
	Email    string `json:"email" binding:"required"`
	Password string `json:"password" binding:"required"`
	Name     string `json:"name" binding:"required"`
	Phone    string `json:"phone"`
}

type LoginResponseUser struct {
	ID        string `json:"id"`
	Name      string `json:"name,omitempty"`
	FirstName string `json:"firstName,omitempty"`
	LastName  string `json:"lastName,omitempty"`
	Email     string `json:"email"`
	Phone     string `json:"phone,omitempty"`
	Role      string `json:"role,omitempty"`
}

type LoginRequest struct {
	Email      string `json:"email"`
	Phone      string `json:"phone"`
	Identifier string `json:"identifier"`
	Password   string `json:"password" binding:"required"`
}

type RefreshRequest struct {
	RefreshToken string `json:"refreshToken" binding:"required"`
}

// ValidateNewPassword enforces minimum length (8 chars) and Bcrypt's 72-byte ceiling.
func ValidateNewPassword(password string) (string, string, bool) {
	if len(strings.TrimSpace(password)) == 0 {
		return "VALIDATION_ERROR", "Şifre zorunludur.", false
	}
	if len(password) < MinNewPasswordLength {
		return "VALIDATION_ERROR", fmt.Sprintf("Şifre en az %d karakter olmalıdır.", MinNewPasswordLength), false
	}
	if len([]byte(password)) > MaxBcryptPasswordBytes {
		return "PASSWORD_TOO_LONG", fmt.Sprintf("Şifre en fazla %d bayt uzunluğunda olabilir.", MaxBcryptPasswordBytes), false
	}
	return "", "", true
}

// UnifiedAccount abstracts an authenticated account from either `users` or `customers` collection
// without destructively merging existing MongoDB collections.
type UnifiedAccount struct {
	ID            primitive.ObjectID
	Email         string
	PasswordHash  string
	Name          string
	FirstName     string
	LastName      string
	Phone         string
	PhoneVerified bool
	Role          string
	IsActive      bool
	Addresses     []models.Address
	Favorites     []primitive.ObjectID
	Collection    string
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

var errAmbiguousPhone = errors.New("ambiguous phone number across multiple accounts")

func findAccountByEmail(ctx context.Context, db *mongo.Database, email string) (*UnifiedAccount, error) {
	normalized := strings.ToLower(strings.TrimSpace(email))

	var user models.User
	err := db.Collection("users").FindOne(ctx, bson.M{"email": normalized}).Decode(&user)
	if err == nil {
		isActive := true
		if user.IsActive != nil {
			isActive = *user.IsActive
		}
		role := strings.TrimSpace(user.Role)
		if role == "" || role == "user" {
			role = "customer"
		}
		return &UnifiedAccount{
			ID:           user.ID,
			Email:        user.Email,
			PasswordHash: user.PasswordHash,
			Name:         user.Name,
			Phone:        user.Phone,
			Role:         role,
			IsActive:     isActive,
			Addresses:    user.Addresses,
			Favorites:    user.Favorites,
			Collection:   "users",
			CreatedAt:    user.CreatedAt,
			UpdatedAt:    user.UpdatedAt,
		}, nil
	}
	if err != mongo.ErrNoDocuments {
		return nil, err
	}

	var customer models.Customer
	err = db.Collection("customers").FindOne(ctx, bson.M{"email": normalized}).Decode(&customer)
	if err == nil {
		name := strings.TrimSpace(customer.Name)
		if name == "" {
			name = strings.TrimSpace(strings.TrimSpace(customer.FirstName) + " " + strings.TrimSpace(customer.LastName))
		}
		if name == "" {
			name = "Kullanıcı"
		}
		role := strings.TrimSpace(customer.Role)
		if role == "" || role == "user" {
			role = "customer"
		}
		return &UnifiedAccount{
			ID:           customer.ID,
			Email:        customer.Email,
			PasswordHash: customer.PasswordHash,
			Name:         name,
			FirstName:    customer.FirstName,
			LastName:     customer.LastName,
			Phone:        customer.Phone,
			Role:         role,
			IsActive:     customer.IsActive,
			Addresses:    customer.Addresses,
			Favorites:    customer.Favorites,
			Collection:   "customers",
			CreatedAt:    customer.CreatedAt,
			UpdatedAt:    customer.UpdatedAt,
		}, nil
	}
	if err != mongo.ErrNoDocuments {
		return nil, err
	}

	return nil, mongo.ErrNoDocuments
}

func extractDigitsOnly(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func buildPhoneLookupVariants(raw string) []string {
	trimmed := strings.TrimSpace(raw)
	digits := extractDigitsOnly(trimmed)
	if len(digits) < 10 {
		return nil
	}

	// Normalize to canonical 10-digit Turkish mobile/landline subscriber number when possible
	core10 := digits
	if len(digits) == 12 && strings.HasPrefix(digits, "90") {
		core10 = digits[2:]
	} else if len(digits) == 11 && strings.HasPrefix(digits, "0") {
		core10 = digits[1:]
	} else if len(digits) == 13 && strings.HasPrefix(digits, "090") {
		core10 = digits[3:]
	}

	seen := map[string]struct{}{}
	var variants []string
	add := func(v string) {
		v = strings.TrimSpace(v)
		if v == "" {
			return
		}
		if _, ok := seen[v]; !ok {
			seen[v] = struct{}{}
			variants = append(variants, v)
		}
	}

	add(trimmed)
	add(digits)
	if len(core10) == 10 {
		add(core10)
		add("0" + core10)
		add("90" + core10)
		add("+90" + core10)
		add(fmt.Sprintf("0%s %s %s %s", core10[0:3], core10[3:6], core10[6:8], core10[8:10]))
		add(fmt.Sprintf("+90 %s %s %s %s", core10[0:3], core10[3:6], core10[6:8], core10[8:10]))
	}
	return variants
}

func findAccountByPhone(ctx context.Context, db *mongo.Database, rawPhone string) (*UnifiedAccount, error) {
	variants := buildPhoneLookupVariants(rawPhone)
	if len(variants) == 0 {
		return nil, mongo.ErrNoDocuments
	}

	filter := bson.M{"phone": bson.M{"$in": variants}}
	matches := make([]*UnifiedAccount, 0, 2)

	if cur, err := db.Collection("users").Find(ctx, filter); err == nil {
		var users []models.User
		if decErr := cur.All(ctx, &users); decErr == nil {
			for _, user := range users {
				isActive := true
				if user.IsActive != nil {
					isActive = *user.IsActive
				}
				role := strings.TrimSpace(user.Role)
				if role == "" || role == "user" {
					role = "customer"
				}
				matches = append(matches, &UnifiedAccount{
					ID:            user.ID,
					Email:         user.Email,
					PasswordHash:  user.PasswordHash,
					Name:          user.Name,
					Phone:         user.Phone,
					PhoneVerified: user.PhoneVerified,
					Role:          role,
					IsActive:      isActive,
					Addresses:     user.Addresses,
					Favorites:     user.Favorites,
					Collection:    "users",
					CreatedAt:     user.CreatedAt,
					UpdatedAt:     user.UpdatedAt,
				})
			}
		}
		cur.Close(ctx)
	} else {
		return nil, err
	}

	if cur, err := db.Collection("customers").Find(ctx, filter); err == nil {
		var customers []models.Customer
		if decErr := cur.All(ctx, &customers); decErr == nil {
			for _, customer := range customers {
				name := strings.TrimSpace(customer.Name)
				if name == "" {
					name = strings.TrimSpace(strings.TrimSpace(customer.FirstName) + " " + strings.TrimSpace(customer.LastName))
				}
				if name == "" {
					name = "Kullanıcı"
				}
				role := strings.TrimSpace(customer.Role)
				if role == "" || role == "user" {
					role = "customer"
				}
				matches = append(matches, &UnifiedAccount{
					ID:            customer.ID,
					Email:         customer.Email,
					PasswordHash:  customer.PasswordHash,
					Name:          name,
					FirstName:     customer.FirstName,
					LastName:      customer.LastName,
					Phone:         customer.Phone,
					PhoneVerified: customer.PhoneVerified,
					Role:          role,
					IsActive:      customer.IsActive,
					Addresses:     customer.Addresses,
					Favorites:     customer.Favorites,
					Collection:    "customers",
					CreatedAt:     customer.CreatedAt,
					UpdatedAt:     customer.UpdatedAt,
				})
			}
		}
		cur.Close(ctx)
	} else {
		return nil, err
	}

	if len(matches) == 0 {
		return nil, mongo.ErrNoDocuments
	}
	if len(matches) > 1 {
		return nil, errAmbiguousPhone
	}
	return matches[0], nil
}

func findAccountByID(ctx context.Context, db *mongo.Database, id primitive.ObjectID) (*UnifiedAccount, error) {
	var user models.User
	err := db.Collection("users").FindOne(ctx, bson.M{"_id": id}).Decode(&user)
	if err == nil {
		isActive := true
		if user.IsActive != nil {
			isActive = *user.IsActive
		}
		role := strings.TrimSpace(user.Role)
		if role == "" || role == "user" {
			role = "customer"
		}
		return &UnifiedAccount{
			ID:           user.ID,
			Email:        user.Email,
			PasswordHash: user.PasswordHash,
			Name:         user.Name,
			Phone:        user.Phone,
			Role:         role,
			IsActive:     isActive,
			Addresses:    user.Addresses,
			Favorites:    user.Favorites,
			Collection:   "users",
			CreatedAt:    user.CreatedAt,
			UpdatedAt:    user.UpdatedAt,
		}, nil
	}
	if err != mongo.ErrNoDocuments {
		return nil, err
	}

	var customer models.Customer
	err = db.Collection("customers").FindOne(ctx, bson.M{"_id": id}).Decode(&customer)
	if err == nil {
		name := strings.TrimSpace(customer.Name)
		if name == "" {
			name = strings.TrimSpace(strings.TrimSpace(customer.FirstName) + " " + strings.TrimSpace(customer.LastName))
		}
		if name == "" {
			name = "Kullanıcı"
		}
		role := strings.TrimSpace(customer.Role)
		if role == "" || role == "user" {
			role = "customer"
		}
		return &UnifiedAccount{
			ID:           customer.ID,
			Email:        customer.Email,
			PasswordHash: customer.PasswordHash,
			Name:         name,
			FirstName:    customer.FirstName,
			LastName:     customer.LastName,
			Phone:        customer.Phone,
			Role:         role,
			IsActive:     customer.IsActive,
			Addresses:    customer.Addresses,
			Favorites:    customer.Favorites,
			Collection:   "customers",
			CreatedAt:    customer.CreatedAt,
			UpdatedAt:    customer.UpdatedAt,
		}, nil
	}
	if err != mongo.ErrNoDocuments {
		return nil, err
	}

	return nil, mongo.ErrNoDocuments
}

func Register(db *mongo.Database, jwtSecret string, accessTTL time.Duration) gin.HandlerFunc {
	return func(c *gin.Context) {
		if db == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "SERVICE_UNAVAILABLE", "message": "Veritabanı bağlantısı kurulamadı."})
			return
		}
		if err := ensureDBConnection(c.Request.Context(), db); err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "SERVICE_UNAVAILABLE", "message": "Veritabanı servisi geçici olarak kullanılamıyor."})
			return
		}

		body, err := io.ReadAll(c.Request.Body)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body", "message": "Geçersiz istek gövdesi."})
			return
		}
		// Security: NEVER log raw registration body (contains plaintext password!)

		if len(bytes.TrimSpace(body)) == 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "request body is required", "message": "İstek gövdesi zorunludur."})
			return
		}

		var payload map[string]interface{}
		if err := json.Unmarshal(body, &payload); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON payload", "message": "Geçersiz JSON formatı."})
			return
		}

		c.Request.Body = io.NopCloser(bytes.NewBuffer(body))

		_, hasFirst := payload["firstName"]
		_, hasLast := payload["lastName"]
		_, hasName := payload["name"]

		refreshTTL := config.AppEnv.RefreshTokenTTL
		if refreshTTL <= 0 {
			refreshTTL = 7 * 24 * time.Hour
		}

		if (hasFirst || hasLast) && !hasName {
			var customerReq RegisterRequest
			if err := c.ShouldBindBodyWith(&customerReq, binding.JSON); err != nil {
				respondValidationError(c, err)
				return
			}
			registerCustomer(c, db, customerReq, jwtSecret, accessTTL, refreshTTL)
			return
		}

		var userReq RegisterUserRequest
		if err := c.ShouldBindBodyWith(&userReq, binding.JSON); err != nil {
			respondValidationError(c, err)
			return
		}
		registerUser(c, db, userReq, jwtSecret, accessTTL, refreshTTL)
	}
}

func respondValidationError(c *gin.Context, err error) {
	var validationErrors validator.ValidationErrors
	if errors.As(err, &validationErrors) {
		details := make([]string, 0, len(validationErrors))
		for _, fieldError := range validationErrors {
			field := lowerCamel(fieldError.Field())
			switch fieldError.Tag() {
			case "required":
				details = append(details, fmt.Sprintf("%s is required", field))
			default:
				details = append(details, fmt.Sprintf("%s is invalid", field))
			}
		}
		c.JSON(http.StatusBadRequest, gin.H{
			"error":   "validation failed",
			"message": "Lütfen zorunlu alanları kontrol edin.",
			"details": details,
		})
		return
	}

	c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body", "message": "İstek doğrulanamadı."})
}

func lowerCamel(field string) string {
	if field == "" {
		return field
	}
	return strings.ToLower(field[:1]) + field[1:]
}

func Login(db *mongo.Database, jwtSecret string, accessTTL, refreshTTL time.Duration) gin.HandlerFunc {
	return func(c *gin.Context) {
		if db == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "SERVICE_UNAVAILABLE", "message": "Veritabanı bağlantısı kurulamadı."})
			return
		}
		if err := ensureDBConnection(c.Request.Context(), db); err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "SERVICE_UNAVAILABLE", "message": "Veritabanı servisi geçici olarak kullanılamıyor."})
			return
		}

		var req LoginRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "VALIDATION_ERROR", "message": "E-posta/telefon ve şifre zorunludur."})
			return
		}

		rawIdentifier := strings.TrimSpace(req.Identifier)
		if rawIdentifier == "" {
			rawIdentifier = strings.TrimSpace(req.Email)
		}
		if rawIdentifier == "" {
			rawIdentifier = strings.TrimSpace(req.Phone)
		}
		if rawIdentifier == "" || strings.TrimSpace(req.Password) == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "VALIDATION_ERROR", "message": "E-posta/telefon ve şifre zorunludur."})
			return
		}

		// Prevent bcrypt 72-byte truncation collisions and oversized DoS payloads
		if len([]byte(req.Password)) > MaxBcryptPasswordBytes {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "INVALID_CREDENTIALS", "message": "E-posta/telefon veya şifre hatalı."})
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		var (
			account        *UnifiedAccount
			err            error
			loggedInByPhone bool
		)
		if strings.Contains(rawIdentifier, "@") {
			account, err = findAccountByEmail(ctx, db, strings.ToLower(rawIdentifier))
		} else {
			loggedInByPhone = true
			account, err = findAccountByPhone(ctx, db, rawIdentifier)
		}
		if errors.Is(err, errAmbiguousPhone) {
			c.JSON(http.StatusConflict, gin.H{
				"error":   "PHONE_LOGIN_AMBIGUOUS",
				"message": "Bu telefon numarası birden fazla hesapla eşleşiyor. Lütfen e-posta adresinizle giriş yapın.",
			})
			return
		}
		if err == mongo.ErrNoDocuments {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "INVALID_CREDENTIALS", "message": "E-posta/telefon veya şifre hatalı."})
			return
		}
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "SERVICE_UNAVAILABLE", "message": "Veritabanı hatası oluştu."})
			return
		}

		// FAZ 03.0 Security: Without SMS OTP verification, block unverified phone login in production.
		if loggedInByPhone && config.AppEnv.Environment == "production" && !account.PhoneVerified {
			c.JSON(http.StatusForbidden, gin.H{
				"error":   "PHONE_VERIFICATION_REQUIRED",
				"message": "Doğrulanmamış telefon numarası ile canlı ortamda giriş yapılamaz. Lütfen e-posta adresinizle giriş yapın.",
			})
			return
		}

		if !account.IsActive {
			c.JSON(http.StatusForbidden, gin.H{"error": "ACCOUNT_DISABLED", "message": "Hesabınız aktif değil."})
			return
		}

		if err := bcrypt.CompareHashAndPassword([]byte(account.PasswordHash), []byte(req.Password)); err != nil {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "INVALID_CREDENTIALS", "message": "E-posta/telefon veya şifre hatalı."})
			return
		}

		tokens, err := issueTokensWithFamily(ctx, db, account.ID, account.Email, account.Role, account.Collection, "", jwtSecret, accessTTL, refreshTTL)
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "SERVICE_UNAVAILABLE", "message": "Oturum oluşturulamadı."})
			return
		}

		setRefreshCookie(c, tokens.RefreshToken, refreshTTL)

		c.JSON(http.StatusOK, gin.H{
			"accessToken":  tokens.AccessToken,
			"token":        tokens.AccessToken,
			"refreshToken": tokens.RefreshToken,
			"expiresIn":    tokens.ExpiresIn,
			"user": LoginResponseUser{
				ID:        account.ID.Hex(),
				Name:      account.Name,
				FirstName: account.FirstName,
				LastName:  account.LastName,
				Email:     account.Email,
				Phone:     account.Phone,
				Role:      account.Role,
			},
		})
	}
}

// Refresh performs atomic conditional refresh token consumption, token family rotation, and reuse detection.
func Refresh(db *mongo.Database, jwtSecret string, accessTTL, refreshTTL time.Duration) gin.HandlerFunc {
	return func(c *gin.Context) {
		if db == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "SERVICE_UNAVAILABLE", "message": "Veritabanı bağlantısı kurulamadı."})
			return
		}
		if err := ensureDBConnection(c.Request.Context(), db); err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "SERVICE_UNAVAILABLE", "message": "Veritabanı servisi geçici olarak kullanılamıyor."})
			return
		}

		plain := readRefreshToken(c)
		if plain == "" {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "AUTH_REQUIRED", "message": "Oturum anahtarı zorunludur."})
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		now := time.Now()
		hash := hashToken(plain)

		// 1. Atomic conditional update: only consumes the token if it is unrevoked AND unexpired!
		var consumedToken models.RefreshToken
		err := db.Collection("refresh_tokens").FindOneAndUpdate(
			ctx,
			bson.M{
				"tokenHash": hash,
				"revoked":   false,
				"expiresAt": bson.M{"$gt": now},
			},
			bson.M{
				"$set": bson.M{
					"revoked":      true,
					"revokedAt":    now,
					"revokeReason": "rotated",
				},
			},
		).Decode(&consumedToken)

		if err != nil {
			if err == mongo.ErrNoDocuments {
				// Determine if this was a token reuse attack, an expired token, or unknown token
				var existing models.RefreshToken
				lookupErr := db.Collection("refresh_tokens").FindOne(ctx, bson.M{"tokenHash": hash}).Decode(&existing)
				if lookupErr == nil {
					if existing.Revoked {
						// TOKEN REUSE DETECTED! Revoke entire token family and all refresh tokens for this user
						revokeFilter := bson.M{"userId": existing.UserID}
						if existing.FamilyID != "" {
							revokeFilter = bson.M{
								"$or": []bson.M{
									{"userId": existing.UserID},
									{"familyId": existing.FamilyID},
								},
							}
						}
						_, _ = db.Collection("refresh_tokens").UpdateMany(ctx, revokeFilter, bson.M{
							"$set": bson.M{
								"revoked":      true,
								"revokedAt":    now,
								"revokeReason": "reuse_detected",
							},
						})
						clearRefreshCookie(c)
						c.JSON(http.StatusUnauthorized, gin.H{
							"error":   "TOKEN_REUSE_DETECTED",
							"message": "Oturum anahtarınız daha önce kullanılmış. Güvenliğiniz için tüm oturumlar kapatıldı.",
						})
						return
					}
					if now.After(existing.ExpiresAt) {
						_, _ = db.Collection("refresh_tokens").UpdateByID(ctx, existing.ID, bson.M{
							"$set": bson.M{"revoked": true, "revokedAt": now, "revokeReason": "expired"},
						})
						clearRefreshCookie(c)
						c.JSON(http.StatusUnauthorized, gin.H{"error": "TOKEN_EXPIRED", "message": "Oturum süreniz doldu."})
						return
					}
				}
				clearRefreshCookie(c)
				c.JSON(http.StatusUnauthorized, gin.H{"error": "TOKEN_INVALID", "message": "Geçersiz oturum anahtarı."})
				return
			}
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "SERVICE_UNAVAILABLE", "message": "Veritabanı hatası oluştu."})
			return
		}

		// 2. Load the account from either `users` or `customers`
		account, err := findAccountByID(ctx, db, consumedToken.UserID)
		if err == mongo.ErrNoDocuments {
			clearRefreshCookie(c)
			c.JSON(http.StatusUnauthorized, gin.H{"error": "USER_NOT_FOUND", "message": "Kullanıcı bulunamadı."})
			return
		}
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "SERVICE_UNAVAILABLE", "message": "Veritabanı hatası oluştu."})
			return
		}
		if !account.IsActive {
			clearRefreshCookie(c)
			c.JSON(http.StatusForbidden, gin.H{"error": "ACCOUNT_DISABLED", "message": "Hesabınız aktif değil."})
			return
		}

		familyID := consumedToken.FamilyID
		if familyID == "" {
			familyID = generateRandomHex(16)
		}

		// 3. Mint new token pair in the same token family
		newTokens, err := issueTokensWithFamily(ctx, db, account.ID, account.Email, account.Role, account.Collection, familyID, jwtSecret, accessTTL, refreshTTL)
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "SERVICE_UNAVAILABLE", "message": "Oturum yenilenemedi."})
			return
		}

		_, _ = db.Collection("refresh_tokens").UpdateByID(ctx, consumedToken.ID, bson.M{
			"$set": bson.M{
				"replacedByToken": newTokens.RefreshTokenID,
				"replacedByHash":  newTokens.RefreshTokenHash,
			},
		})

		setRefreshCookie(c, newTokens.RefreshToken, refreshTTL)

		c.JSON(http.StatusOK, gin.H{
			"accessToken":  newTokens.AccessToken,
			"token":        newTokens.AccessToken,
			"refreshToken": newTokens.RefreshToken,
			"expiresIn":    newTokens.ExpiresIn,
			"user": LoginResponseUser{
				ID:        account.ID.Hex(),
				Name:      account.Name,
				FirstName: account.FirstName,
				LastName:  account.LastName,
				Email:     account.Email,
				Phone:     account.Phone,
				Role:      account.Role,
			},
		})
	}
}

func Logout(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		plain := readRefreshToken(c)
		clearRefreshCookie(c)

		if plain == "" {
			c.JSON(http.StatusOK, gin.H{"message": "logged out", "success": true})
			return
		}

		if db != nil {
			ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
			defer cancel()

			hash := hashToken(plain)
			now := time.Now()
			_, _ = db.Collection("refresh_tokens").UpdateOne(
				ctx,
				bson.M{"tokenHash": hash},
				bson.M{"$set": bson.M{"revoked": true, "revokedAt": now, "revokeReason": "logout"}},
			)
		}

		c.JSON(http.StatusOK, gin.H{"message": "logged out", "success": true})
	}
}

func readRefreshToken(c *gin.Context) string {
	var req RefreshRequest
	if err := c.ShouldBindJSON(&req); err == nil {
		if trimmed := strings.TrimSpace(req.RefreshToken); trimmed != "" {
			return trimmed
		}
	}

	cookieName := getRefreshCookieName(c)
	if cookieToken, err := c.Cookie(cookieName); err == nil {
		if trimmed := strings.TrimSpace(cookieToken); trimmed != "" {
			return trimmed
		}
	}

	if cookieName != refreshCookieName {
		if cookieToken, err := c.Cookie(refreshCookieName); err == nil {
			if trimmed := strings.TrimSpace(cookieToken); trimmed != "" {
				return trimmed
			}
		}
	}

	return ""
}

func isStagingRequestContext(c *gin.Context) bool {
	if config.AppEnv.Environment == "staging" {
		return true
	}
	if strings.Contains(strings.ToLower(c.GetHeader("X-Forwarded-Prefix")), "staging") {
		return true
	}
	if strings.HasPrefix(strings.ToLower(c.Request.URL.Path), "/staging/") {
		return true
	}
	return false
}

func getRefreshCookieName(c *gin.Context) string {
	if isStagingRequestContext(c) {
		return "refresh_token_staging"
	}
	return refreshCookieName
}

func getRefreshCookiePath(c *gin.Context) string {
	if strings.Contains(strings.ToLower(c.GetHeader("X-Forwarded-Prefix")), "staging") ||
		strings.HasPrefix(strings.ToLower(c.Request.URL.Path), "/staging/") {
		return "/staging"
	}
	return "/"
}

func setRefreshCookie(c *gin.Context, refreshToken string, refreshTTL time.Duration) {
	c.SetSameSite(http.SameSiteLaxMode)
	isSecure := config.AppEnv.Environment == "production" || config.AppEnv.Environment == "staging"
	c.SetCookie(
		getRefreshCookieName(c),
		refreshToken,
		int(refreshTTL.Seconds()),
		getRefreshCookiePath(c),
		"",
		isSecure,
		true,
	)
}

func clearRefreshCookie(c *gin.Context) {
	c.SetSameSite(http.SameSiteLaxMode)
	isSecure := config.AppEnv.Environment == "production" || config.AppEnv.Environment == "staging"
	c.SetCookie(getRefreshCookieName(c), "", -1, getRefreshCookiePath(c), "", isSecure, true)
	if getRefreshCookiePath(c) != "/" {
		c.SetCookie(getRefreshCookieName(c), "", -1, "/", "", isSecure, true)
	}
}

func registerCustomer(c *gin.Context, db *mongo.Database, req RegisterRequest, jwtSecret string, accessTTL, refreshTTL time.Duration) {
	email := strings.ToLower(strings.TrimSpace(req.Email))
	firstName := strings.TrimSpace(req.FirstName)
	lastName := strings.TrimSpace(req.LastName)

	if email == "" || firstName == "" || lastName == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "VALIDATION_ERROR", "message": "Ad, soyad, e-posta ve şifre zorunludur."})
		return
	}

	if errCode, errMsg, ok := ValidateNewPassword(req.Password); !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": errCode, "message": errMsg})
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()

	existing, err := findAccountByEmail(ctx, db, email)
	if err != nil && err != mongo.ErrNoDocuments {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "SERVICE_UNAVAILABLE", "message": "Veritabanı hatası oluştu."})
		return
	}
	if existing != nil {
		c.JSON(http.StatusConflict, gin.H{"error": "EMAIL_EXISTS", "message": "Bu e-posta adresi ile kayıtlı bir hesap zaten var."})
		return
	}

	if phoneTrimmed := strings.TrimSpace(req.Phone); phoneTrimmed != "" {
		existingPhone, phoneErr := findAccountByPhone(ctx, db, phoneTrimmed)
		if errors.Is(phoneErr, errAmbiguousPhone) || existingPhone != nil {
			c.JSON(http.StatusConflict, gin.H{"error": "PHONE_EXISTS", "message": "Bu telefon numarası ile kayıtlı bir hesap zaten var."})
			return
		}
		if phoneErr != nil && phoneErr != mongo.ErrNoDocuments {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "SERVICE_UNAVAILABLE", "message": "Veritabanı hatası oluştu."})
			return
		}
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "password hash failed"})
		return
	}

	now := time.Now()
	fullName := strings.TrimSpace(firstName + " " + lastName)
	customer := models.Customer{
		FirstName:    firstName,
		LastName:     lastName,
		Name:         fullName,
		Email:        email,
		Phone:        strings.TrimSpace(req.Phone),
		PasswordHash: string(hash),
		IsActive:     true,
		Role:         "customer",
		Addresses:    []models.Address{},
		Favorites:    []primitive.ObjectID{},
		CreatedAt:    now,
		UpdatedAt:    now,
	}

	res, err := db.Collection("customers").InsertOne(ctx, customer)
	if err != nil {
		if mongo.IsDuplicateKeyError(err) {
			c.JSON(http.StatusConflict, gin.H{"error": "EMAIL_EXISTS", "message": "Bu e-posta adresi ile kayıtlı bir hesap zaten var."})
			return
		}
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "SERVICE_UNAVAILABLE", "message": "Kullanıcı kaydedilemedi."})
		return
	}

	id, _ := res.InsertedID.(primitive.ObjectID)
	tokens, err := issueTokensWithFamily(ctx, db, id, email, "customer", "customers", "", jwtSecret, accessTTL, refreshTTL)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "SERVICE_UNAVAILABLE", "message": "Oturum oluşturulamadı."})
		return
	}

	setRefreshCookie(c, tokens.RefreshToken, refreshTTL)

	c.JSON(http.StatusCreated, gin.H{
		"message":      "User registered successfully",
		"accessToken":  tokens.AccessToken,
		"refreshToken": tokens.RefreshToken,
		"expiresIn":    tokens.ExpiresIn,
		"user": gin.H{
			"id":        id.Hex(),
			"name":      fullName,
			"firstName": firstName,
			"lastName":  lastName,
			"email":     email,
			"phone":     customer.Phone,
			"role":      "customer",
		},
	})
}

func registerUser(c *gin.Context, db *mongo.Database, req RegisterUserRequest, jwtSecret string, accessTTL, refreshTTL time.Duration) {
	email := strings.ToLower(strings.TrimSpace(req.Email))
	name := strings.TrimSpace(req.Name)
	if email == "" || len(name) < 2 || len(name) > 100 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "VALIDATION_ERROR", "message": "Geçerli bir ad soyad ve e-posta giriniz."})
		return
	}

	if errCode, errMsg, ok := ValidateNewPassword(req.Password); !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": errCode, "message": errMsg})
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()

	existing, err := findAccountByEmail(ctx, db, email)
	if err != nil && err != mongo.ErrNoDocuments {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "SERVICE_UNAVAILABLE", "message": "Veritabanı hatası oluştu."})
		return
	}
	if existing != nil {
		c.JSON(http.StatusConflict, gin.H{"error": "EMAIL_EXISTS", "message": "Bu e-posta adresi ile kayıtlı bir hesap zaten var."})
		return
	}

	if phoneTrimmed := strings.TrimSpace(req.Phone); phoneTrimmed != "" {
		existingPhone, phoneErr := findAccountByPhone(ctx, db, phoneTrimmed)
		if errors.Is(phoneErr, errAmbiguousPhone) || existingPhone != nil {
			c.JSON(http.StatusConflict, gin.H{"error": "PHONE_EXISTS", "message": "Bu telefon numarası ile kayıtlı bir hesap zaten var."})
			return
		}
		if phoneErr != nil && phoneErr != mongo.ErrNoDocuments {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "SERVICE_UNAVAILABLE", "message": "Veritabanı hatası oluştu."})
			return
		}
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "password hash failed"})
		return
	}

	now := time.Now()
	isActive := true
	user := models.User{
		Email:        email,
		PasswordHash: string(hash),
		Name:         name,
		Phone:        strings.TrimSpace(req.Phone),
		Role:         "customer",
		IsActive:     &isActive,
		Addresses:    []models.Address{},
		Favorites:    []primitive.ObjectID{},
		CreatedAt:    now,
		UpdatedAt:    now,
	}

	res, err := db.Collection("users").InsertOne(ctx, user)
	if err != nil {
		if mongo.IsDuplicateKeyError(err) {
			c.JSON(http.StatusConflict, gin.H{"error": "EMAIL_EXISTS", "message": "Bu e-posta adresi ile kayıtlı bir hesap zaten var."})
			return
		}
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "SERVICE_UNAVAILABLE", "message": "Kullanıcı kaydedilemedi."})
		return
	}

	id, _ := res.InsertedID.(primitive.ObjectID)
	tokens, err := issueTokensWithFamily(ctx, db, id, email, "customer", "users", "", jwtSecret, accessTTL, refreshTTL)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "SERVICE_UNAVAILABLE", "message": "Oturum oluşturulamadı."})
		return
	}

	setRefreshCookie(c, tokens.RefreshToken, refreshTTL)

	c.JSON(http.StatusCreated, gin.H{
		"accessToken":  tokens.AccessToken,
		"refreshToken": tokens.RefreshToken,
		"expiresIn":    tokens.ExpiresIn,
		"user": gin.H{
			"id":    id.Hex(),
			"name":  name,
			"email": email,
			"phone": user.Phone,
			"role":  "customer",
		},
	})
}

type issuedTokens struct {
	AccessToken      string
	RefreshToken     string
	RefreshTokenID   primitive.ObjectID
	RefreshTokenHash string
	FamilyID         string
	ExpiresIn        int64
}

func issueTokens(c *gin.Context, db *mongo.Database, userID primitive.ObjectID, email, role, secret string, accessTTL, refreshTTL time.Duration) (*issuedTokens, error) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	tokens, err := issueTokensWithFamily(ctx, db, userID, email, role, "customers", "", secret, accessTTL, refreshTTL)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "SERVICE_UNAVAILABLE", "message": "Oturum anahtarı üretilemedi."})
		return nil, err
	}
	return tokens, nil
}

func issueTokensWithFamily(
	ctx context.Context,
	db *mongo.Database,
	userID primitive.ObjectID,
	email, role, sourceCollection, familyID, secret string,
	accessTTL, refreshTTL time.Duration,
) (*issuedTokens, error) {
	now := time.Now()
	if role == "" || role == "user" {
		role = "customer"
	}
	if accessTTL <= 0 {
		accessTTL = 20 * time.Minute
	}
	if refreshTTL <= 0 {
		refreshTTL = 7 * 24 * time.Hour
	}

	accessJTI := generateRandomHex(16)
	claims := jwt.MapClaims{
		"sub":      userID.Hex(),
		"userId":   userID.Hex(),
		"role":     role,
		"email":    email,
		"tokenUse": "access",
		"jti":      accessJTI,
		"iat":      now.Unix(),
		"exp":      now.Add(accessTTL).Unix(),
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	accessToken, err := token.SignedString([]byte(secret))
	if err != nil {
		return nil, err
	}

	plainRefresh := generateRefreshString()
	if plainRefresh == "" {
		return nil, errors.New("could not generate refresh token")
	}
	hashed := hashToken(plainRefresh)
	refreshJTI := generateRandomHex(16)
	if familyID == "" {
		familyID = generateRandomHex(16)
	}

	refresh := models.RefreshToken{
		UserID:           userID,
		TokenHash:        hashed,
		JTI:              refreshJTI,
		FamilyID:         familyID,
		SourceCollection: sourceCollection,
		ExpiresAt:        now.Add(refreshTTL),
		Revoked:          false,
		CreatedAt:        now,
	}

	res, err := db.Collection("refresh_tokens").InsertOne(ctx, refresh)
	if err != nil {
		return nil, err
	}

	refreshID, _ := res.InsertedID.(primitive.ObjectID)
	return &issuedTokens{
		AccessToken:      accessToken,
		RefreshToken:     plainRefresh,
		RefreshTokenID:   refreshID,
		RefreshTokenHash: hashed,
		FamilyID:         familyID,
		ExpiresIn:        int64(accessTTL.Seconds()),
	}, nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func generateRefreshString() string {
	return generateRandomHex(32)
}

func generateRandomHex(numBytes int) string {
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		return ""
	}
	return hex.EncodeToString(buf)
}

package handlers

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"

	"backend/internal/models"
)

const estimatedCostPerImageUSD = 0.04

type AIImageAuditSummary struct {
	TotalProducts       int     `json:"totalProducts"`
	WithValidImages     int     `json:"withValidImages"`
	MissingImages       int     `json:"missingImages"`
	BrokenImages        int     `json:"brokenImages"`
	AIGeneratedCount    int     `json:"aiGeneratedCount"`
	PendingReviewCount  int     `json:"pendingReviewCount"`
	EstimatedRemainingUSD float64 `json:"estimatedRemainingUSD"`
	RealizedCostUSD     float64 `json:"realizedCostUSD"`
	ProviderConfigured  bool    `json:"providerConfigured"`
	ProviderName        string  `json:"providerName"`
}

type AIProductImageEntry struct {
	ID                  string   `json:"id"`
	Name                string   `json:"name"`
	Brand               string   `json:"brand"`
	Barcode             string   `json:"barcode"`
	Category            []string `json:"category"`
	ImagePath           string   `json:"imagePath"`
	OriginalImagePath   string   `json:"originalImagePath"`
	AIImageCandidatePath string  `json:"aiImageCandidatePath"`
	AIImageStatus       string   `json:"aiImageStatus"`
	AIImageMode         string   `json:"aiImageMode"`
	AIImagePrompt       string   `json:"aiImagePrompt"`
	AIImageCostUSD      float64  `json:"aiImageCostUSD"`
	IssueType           string   `json:"issueType"` // "missing" | "broken" | "ok" | "pending_review"
}

func resolveActivePublicRoot() string {
	if _, err := os.Stat(publicRootDir); err == nil {
		return publicRootDir
	}
	return "./public"
}

func BuildEcommerceStudioPrompt(p models.Product) (prompt string, mode string) {
	cat := "Market Ürünü"
	if len(p.Category) > 0 {
		cat = p.Category[0]
	}
	brand := strings.TrimSpace(p.Brand)
	name := strings.TrimSpace(p.Name)

	// Verified national/international brands vs representative unverified packaging
	verifiedBrands := []string{
		"ülker", "eti", "torku", "pınar", "sütaş", "içim", "danone", "nescafe", "nestle",
		"jacobs", "kahve dünyası", "mehmet efendi", "dalin", "pantene", "elidor", "clear",
		"head", "shoulders", "orkid", "molped", "kotex", "dalan", "ipek", "banat", "derby",
		"domestos", "omo", "dove", "signal", "axe", "knorr", "lezita",
	}

	isVerifiedBrand := false
	lowerBrand := strings.ToLower(brand + " " + name)
	for _, vb := range verifiedBrands {
		if strings.Contains(lowerBrand, vb) {
			isVerifiedBrand = true
			break
		}
	}

	if isVerifiedBrand {
		mode = "verified_brand"
	} else {
		mode = "representative_review"
	}

	prompt = fmt.Sprintf(
		"Photorealistic commercial studio product photography of %s (Category: %s, Brand: %s). "+
			"1:1 square aspect ratio, 1024x1024 resolution, pure solid white (#FFFFFF) background, "+
			"soft natural contact shadow beneath the product, centered full packaging visible, "+
			"consistent studio lighting, vibrant natural colors, no price tags, no promotional text, no watermark.",
		name, cat, brand,
	)
	return prompt, mode
}

// GET /admin/api/images/audit
func AdminAuditProductImages(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
		defer cancel()

		filter := bson.M{"isDeleted": bson.M{"$ne": true}}
		cursor, err := db.Collection("products").Find(ctx, filter)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to query products"})
			return
		}
		defer cursor.Close(ctx)

		products, err := decodeProducts(ctx, cursor)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to decode products"})
			return
		}

		rootDir := resolveActivePublicRoot()
		summary := AIImageAuditSummary{
			TotalProducts:      len(products),
			ProviderConfigured: os.Getenv("GEMINI_API_KEY") != "" || os.Getenv("OPENAI_API_KEY") != "",
			ProviderName:       "Gemini Imagen / OpenAI Studio Pipeline",
		}

		items := make([]AIProductImageEntry, 0, len(products))
		filterStatus := strings.TrimSpace(c.Query("status")) // "missing" | "broken" | "pending_review" | "ai_generated" | "all"

		for _, p := range products {
			imgPath := strings.TrimSpace(p.ImagePath)
			issue := "ok"

			if imgPath == "" {
				issue = "missing"
				summary.MissingImages++
			} else {
				cleanRel := strings.TrimPrefix(path.Clean("/"+imgPath), "/")
				fullDiskPath := filepath.Join(rootDir, filepath.FromSlash(cleanRel))
				if _, statErr := os.Stat(fullDiskPath); statErr != nil && !strings.HasPrefix(imgPath, "http") {
					// If running outside container where uploads volume isn't mounted, treat non-empty uploads/products/* as valid unless marked broken
					if !strings.HasPrefix(cleanRel, "uploads/products/") {
						issue = "broken"
						summary.BrokenImages++
					} else {
						summary.WithValidImages++
					}
				} else {
					summary.WithValidImages++
				}
			}

			if p.AIImageStatus == "approved" || p.AIImageStatus == "generated" {
				summary.AIGeneratedCount++
			}
			if p.AIImageStatus == "pending_review" || p.AIImageCandidatePath != "" {
				summary.PendingReviewCount++
				if issue == "ok" {
					issue = "pending_review"
				}
			}
			summary.RealizedCostUSD += p.AIImageCostUSD

			if filterStatus != "" && filterStatus != "all" {
				if filterStatus == "missing" && issue != "missing" {
					continue
				}
				if filterStatus == "broken" && issue != "broken" {
					continue
				}
				if filterStatus == "pending_review" && p.AIImageCandidatePath == "" && p.AIImageStatus != "pending_review" {
					continue
				}
				if filterStatus == "ai_generated" && p.AIImageStatus == "" {
					continue
				}
			}

			prompt, mode := BuildEcommerceStudioPrompt(p)
			if p.AIImagePrompt != "" {
				prompt = p.AIImagePrompt
			}
			if p.AIImageMode != "" {
				mode = p.AIImageMode
			}

			items = append(items, AIProductImageEntry{
				ID:                   p.ID.Hex(),
				Name:                 p.Name,
				Brand:                p.Brand,
				Barcode:              p.Barcode,
				Category:             []string(p.Category),
				ImagePath:            p.ImagePath,
				OriginalImagePath:    p.OriginalImagePath,
				AIImageCandidatePath: p.AIImageCandidatePath,
				AIImageStatus:        p.AIImageStatus,
				AIImageMode:          mode,
				AIImagePrompt:        prompt,
				AIImageCostUSD:       p.AIImageCostUSD,
				IssueType:            issue,
			})
		}

		remaining := summary.MissingImages + summary.BrokenImages
		summary.EstimatedRemainingUSD = float64(remaining) * estimatedCostPerImageUSD

		c.JSON(http.StatusOK, gin.H{
			"summary": summary,
			"items":   items,
		})
	}
}

// POST /admin/api/products/:id/ai-image/generate
// Generates or stages an AI studio product image candidate without overwriting the live image until approved (or immediately if autoApprove=true).
func AdminGenerateProductAIImage(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, err := primitive.ObjectIDFromHex(c.Param("id"))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid product id"})
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 60*time.Second)
		defer cancel()

		var raw bson.M
		if err := db.Collection("products").FindOne(ctx, bson.M{"_id": id, "isDeleted": bson.M{"$ne": true}}).Decode(&raw); err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "product not found"})
			return
		}
		product, err := normalizeProductDocument(raw)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "decode error"})
			return
		}

		// Accept either a multipart uploaded WebP candidate from the batch processor OR trigger server-side Gemini Imagen API
		prompt, mode := BuildEcommerceStudioPrompt(product)
		if customPrompt := strings.TrimSpace(c.PostForm("prompt")); customPrompt != "" {
			prompt = customPrompt
		}
		autoApprove := strings.EqualFold(strings.TrimSpace(c.DefaultQuery("autoApprove", "false")), "true") ||
			strings.EqualFold(strings.TrimSpace(c.PostForm("autoApprove")), "true")

		var candidatePath string
		var costIncurred float64

		fileHeader, fileErr := c.FormFile("image")
		if fileErr == nil && fileHeader != nil {
			savedPath, saveErr := saveNamedProductImage(fileHeader, product.ID.Hex(), product.Barcode)
			if saveErr != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": saveErr.Error()})
				return
			}
			candidatePath = savedPath
			costIncurred = estimatedCostPerImageUSD
		} else {
			// Server-side AI generation via GEMINI_API_KEY
			apiKey := strings.TrimSpace(os.Getenv("GEMINI_API_KEY"))
			if apiKey == "" {
				c.JSON(http.StatusServiceUnavailable, gin.H{
					"error":   "ai_provider_key_missing",
					"message": "Sunucu ortam değişkenlerinde GEMINI_API_KEY tanımlı değil veya multipart görsel gönderilmedi.",
					"prompt":  prompt,
					"mode":    mode,
				})
				return
			}

			generatedBytes, genErr := callGeminiImagenAPI(ctx, apiKey, prompt)
			if genErr != nil {
				c.JSON(http.StatusBadGateway, gin.H{"error": genErr.Error()})
				return
			}
			savedPath, saveErr := saveRawProductImageBytes(generatedBytes, product.ID.Hex(), product.Barcode, ".webp")
			if saveErr != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": saveErr.Error()})
				return
			}
			candidatePath = savedPath
			costIncurred = estimatedCostPerImageUSD
		}

		now := time.Now()
		updateSet := bson.M{
			"aiImageCandidatePath": candidatePath,
			"aiImageStatus":        "pending_review",
			"aiImageMode":          mode,
			"aiImagePrompt":        prompt,
			"aiImageCostUSD":       product.AIImageCostUSD + costIncurred,
			"aiImageUpdatedAt":     now,
		}

		// Preserve original image backup if not already backed up
		if product.OriginalImagePath == "" && strings.TrimSpace(product.ImagePath) != "" {
			updateSet["originalImagePath"] = product.ImagePath
		}

		if autoApprove {
			updateSet["imagePath"] = candidatePath
			updateSet["aiImageStatus"] = "approved"
		}

		_, err = db.Collection("products").UpdateOne(
			ctx,
			bson.M{"_id": id},
			bson.M{"$set": updateSet},
		)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update product image metadata"})
			return
		}

		c.JSON(http.StatusOK, gin.H{
			"ok":                   true,
			"productId":            id.Hex(),
			"aiImageCandidatePath": candidatePath,
			"imagePath":             updateSet["imagePath"],
			"aiImageStatus":        updateSet["aiImageStatus"],
			"aiImageMode":          mode,
			"aiImagePrompt":        prompt,
			"costUSD":              costIncurred,
		})
	}
}

// POST /admin/api/products/:id/ai-image/approve
func AdminApproveProductAIImage(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, err := primitive.ObjectIDFromHex(c.Param("id"))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid product id"})
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
		defer cancel()

		var raw bson.M
		if err := db.Collection("products").FindOne(ctx, bson.M{"_id": id, "isDeleted": bson.M{"$ne": true}}).Decode(&raw); err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "product not found"})
			return
		}
		product, err := normalizeProductDocument(raw)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "decode error"})
			return
		}

		candidate := strings.TrimSpace(product.AIImageCandidatePath)
		if candidate == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "no pending AI image candidate to approve"})
			return
		}

		now := time.Now()
		updateSet := bson.M{
			"imagePath":        candidate,
			"aiImageStatus":    "approved",
			"aiImageUpdatedAt": now,
		}
		if product.OriginalImagePath == "" && strings.TrimSpace(product.ImagePath) != "" && product.ImagePath != candidate {
			updateSet["originalImagePath"] = product.ImagePath
		}

		if _, err := db.Collection("products").UpdateOne(ctx, bson.M{"_id": id}, bson.M{"$set": updateSet}); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to approve AI image"})
			return
		}

		c.JSON(http.StatusOK, gin.H{
			"ok":                true,
			"productId":         id.Hex(),
			"imagePath":         candidate,
			"originalImagePath": updateSet["originalImagePath"],
			"aiImageStatus":     "approved",
		})
	}
}

// POST /admin/api/products/:id/ai-image/revert
// Reverts product imagePath back to originalImagePath without deleting any files.
func AdminRevertProductImage(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, err := primitive.ObjectIDFromHex(c.Param("id"))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid product id"})
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
		defer cancel()

		var raw bson.M
		if err := db.Collection("products").FindOne(ctx, bson.M{"_id": id, "isDeleted": bson.M{"$ne": true}}).Decode(&raw); err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "product not found"})
			return
		}
		product, err := normalizeProductDocument(raw)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "decode error"})
			return
		}

		now := time.Now()
		update := bson.M{
			"$set": bson.M{
				"imagePath":        product.OriginalImagePath,
				"aiImageStatus":    "reverted",
				"aiImageUpdatedAt": now,
			},
		}

		if _, err := db.Collection("products").UpdateOne(ctx, bson.M{"_id": id}, update); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to revert product image"})
			return
		}

		c.JSON(http.StatusOK, gin.H{
			"ok":            true,
			"productId":     id.Hex(),
			"imagePath":     product.OriginalImagePath,
			"aiImageStatus": "reverted",
		})
	}
}

func sanitizeFileIdentifier(value string) string {
	cleaned := strings.TrimSpace(value)
	var b strings.Builder
	for _, r := range cleaned {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func saveNamedProductImage(fileHeader *multipart.FileHeader, productIDHex string, barcode string) (string, error) {
	ext := strings.ToLower(filepath.Ext(fileHeader.Filename))
	if ext == "" {
		ext = ".webp"
	}
	allowed := map[string]bool{".webp": true, ".jpg": true, ".jpeg": true, ".png": true}
	if !allowed[ext] {
		return "", fmt.Errorf("unsupported extension: %s", ext)
	}
	in, err := fileHeader.Open()
	if err != nil {
		return "", err
	}
	defer in.Close()
	data, err := io.ReadAll(in)
	if err != nil {
		return "", err
	}
	return saveRawProductImageBytes(data, productIDHex, barcode, ext)
}

func saveStreamProductImage(file io.Reader, filenameHint string) (string, error) {
	rootDir := resolveActivePublicRoot()
	dir := filepath.Join(rootDir, "uploads", "products")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	fullPath := filepath.Join(dir, filenameHint)
	out, err := os.Create(fullPath)
	if err != nil {
		return "", err
	}
	defer out.Close()
	if _, err := io.Copy(out, file); err != nil {
		return "", err
	}
	return path.Join("uploads", "products", filenameHint), nil
}

func saveRawProductImageBytes(data []byte, productIDHex string, barcode string, ext string) (string, error) {
	baseName := sanitizeFileIdentifier(barcode)
	if baseName == "" {
		baseName = sanitizeFileIdentifier(productIDHex)
	} else {
		baseName = baseName + "_" + sanitizeFileIdentifier(productIDHex)
	}
	filename := fmt.Sprintf("ai_%s%s", baseName, ext)
	return saveStreamProductImage(bytes.NewReader(data), filename)
}

func callGeminiImagenAPI(ctx context.Context, apiKey string, prompt string) ([]byte, error) {
	endpoint := fmt.Sprintf("https://generativelanguage.googleapis.com/v1beta/models/imagen-3.0-generate-002:predict?key=%s", apiKey)
	payload := map[string]interface{}{
		"instances": []map[string]interface{}{
			{"prompt": prompt},
		},
		"parameters": map[string]interface{}{
			"sampleCount": 1,
			"aspectRatio": "1:1",
		},
	}
	bodyBytes, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	respData, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("gemini image API returned %d: %s", resp.StatusCode, string(respData))
	}

	var parsed struct {
		Predictions []struct {
			BytesBase64Encoded string `json:"bytesBase64Encoded"`
		} `json:"predictions"`
	}
	if err := json.Unmarshal(respData, &parsed); err != nil || len(parsed.Predictions) == 0 {
		return nil, fmt.Errorf("unexpected response from gemini image API")
	}

	return base64.StdEncoding.DecodeString(parsed.Predictions[0].BytesBase64Encoded)
}

package handlers

import (
	"bytes"
	"context"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"

	"backend/internal/models"
)

const (
	defaultSliderWidth       = 1536
	defaultSliderHeight      = 1024
	defaultSliderAspectRatio = 1.5
	maxSliderImageBytes      = 6 << 20 // 6 MB
)

var allowedSliderTargetTypes = map[string]bool{
	models.SliderTargetNone:     true,
	models.SliderTargetProduct:  true,
	models.SliderTargetCategory: true,
	models.SliderTargetCampaign: true,
}

type savedSliderImage struct {
	ImagePath   string
	Width       int
	Height      int
	AspectRatio float64
}

func saveValidatedSliderImage(file *multipart.FileHeader) (savedSliderImage, error) {
	if file == nil {
		return savedSliderImage{}, fmt.Errorf("image file is required")
	}
	if file.Size <= 0 {
		return savedSliderImage{}, fmt.Errorf("image file is empty")
	}
	if file.Size > maxSliderImageBytes {
		return savedSliderImage{}, fmt.Errorf("görsel boyutu en fazla 6 MB olabilir")
	}

	ext := strings.ToLower(filepath.Ext(filepath.Base(file.Filename)))
	allowedExt := map[string]bool{
		".png":  true,
		".jpg":  true,
		".jpeg": true,
		".webp": true,
	}
	if !allowedExt[ext] {
		return savedSliderImage{}, fmt.Errorf("desteklenmeyen dosya uzantısı (%s): yalnızca PNG, JPG, JPEG veya WEBP yüklenebilir", ext)
	}

	src, err := file.Open()
	if err != nil {
		return savedSliderImage{}, fmt.Errorf("dosya açılamadı")
	}
	defer src.Close()

	data, err := io.ReadAll(io.LimitReader(src, maxSliderImageBytes+1))
	if err != nil {
		return savedSliderImage{}, fmt.Errorf("dosya okunamadı")
	}
	if int64(len(data)) > maxSliderImageBytes {
		return savedSliderImage{}, fmt.Errorf("görsel boyutu en fazla 6 MB olabilir")
	}

	// Verify real MIME content via magic bytes (prevents renamed scripts/HTML/SVG)
	detected := http.DetectContentType(data)
	validMime := map[string]bool{
		"image/png":  true,
		"image/jpeg": true,
		"image/webp": true,
	}
	if !validMime[detected] {
		return savedSliderImage{}, fmt.Errorf("geçersiz görsel içeriği (%s): dosya gerçek PNG, JPEG veya WEBP olmalıdır", detected)
	}
	// Ensure extension matches magic bytes
	if (detected == "image/png" && ext != ".png") ||
		(detected == "image/jpeg" && ext != ".jpg" && ext != ".jpeg") ||
		(detected == "image/webp" && ext != ".webp") {
		return savedSliderImage{}, fmt.Errorf("dosya uzantısı (%s) içerik tipiyle (%s) uyuşmuyor", ext, detected)
	}

	width, height := defaultSliderWidth, defaultSliderHeight
	aspectRatio := defaultSliderAspectRatio
	if cfg, _, decErr := image.DecodeConfig(bytes.NewReader(data)); decErr == nil && cfg.Width > 0 && cfg.Height > 0 {
		width = cfg.Width
		height = cfg.Height
		aspectRatio = float64(cfg.Width) / float64(cfg.Height)
	} else if detected == "image/webp" {
		// Standard library lacks webp decoder; preserve safe 3:2 metadata for webp uploads
		width = defaultSliderWidth
		height = defaultSliderHeight
		aspectRatio = defaultSliderAspectRatio
	} else {
		return savedSliderImage{}, fmt.Errorf("görsel dosyası bozuk veya okunamıyor")
	}

	dir := filepath.Join(resolveUploadRootDir(), "uploads", "sliders")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return savedSliderImage{}, fmt.Errorf("slider dizini oluşturulamadı")
	}

	filename := "slider_" + primitive.NewObjectID().Hex() + ext
	fullPath := filepath.Join(dir, filename)
	if err := os.WriteFile(fullPath, data, 0o644); err != nil {
		return savedSliderImage{}, fmt.Errorf("görsel kaydedilemedi")
	}

	return savedSliderImage{
		ImagePath:   path.Join("uploads", "sliders", filename),
		Width:       width,
		Height:      height,
		AspectRatio: aspectRatio,
	}, nil
}

func normalizeSliderTargetType(raw string) (string, error) {
	v := strings.ToLower(strings.TrimSpace(raw))
	if v == "" {
		return models.SliderTargetNone, nil
	}
	if !allowedSliderTargetTypes[v] {
		return "", fmt.Errorf("geçersiz yönlendirme türü: %s (none, product, category, campaign olmalı)", raw)
	}
	return v, nil
}

func parseOptionalTime(raw string) (*time.Time, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return nil, nil
	}
	layouts := []string{
		time.RFC3339,
		"2006-01-02T15:04:05",
		"2006-01-02T15:04",
		"2006-01-02 15:04:05",
		"2006-01-02 15:04",
		"2006-01-02",
	}
	loc, locErr := time.LoadLocation("Europe/Istanbul")
	if locErr != nil {
		loc = time.UTC
	}
	for _, layout := range layouts {
		if layout == time.RFC3339 {
			if t, err := time.Parse(layout, v); err == nil {
				return &t, nil
			}
		} else {
			if t, err := time.ParseInLocation(layout, v, loc); err == nil {
				utc := t.UTC()
				return &utc, nil
			}
		}
	}
	return nil, fmt.Errorf("geçersiz tarih formatı: %s", raw)
}

func sanitizeSliderImagePath(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if strings.HasPrefix(trimmed, "http://") || strings.HasPrefix(trimmed, "https://") {
		return trimmed
	}
	clean := path.Clean("/" + trimmed)
	clean = strings.TrimPrefix(clean, "/")
	if strings.HasPrefix(clean, "public/") {
		clean = strings.TrimPrefix(clean, "public/")
	}
	if strings.Contains(clean, "..") {
		return ""
	}
	return clean
}

func sliderImageURL(s models.Slider) string {
	if strings.HasPrefix(s.ImageURL, "http://") || strings.HasPrefix(s.ImageURL, "https://") {
		return s.ImageURL
	}
	if strings.HasPrefix(s.ImagePath, "http://") || strings.HasPrefix(s.ImagePath, "https://") {
		return s.ImagePath
	}
	if strings.TrimSpace(s.ImagePath) != "" {
		p := strings.TrimPrefix(strings.TrimSpace(s.ImagePath), "/")
		if strings.HasPrefix(p, "public/") {
			return "/" + p
		}
		return "/public/" + p
	}
	return ""
}

// SeedDefaultSlidersIfEmpty populates the initial 6 existing 1536x1024 Her Eve Market sliders
// when the sliders collection is empty so the mobile app never renders an empty hero carousel.
func SeedDefaultSlidersIfEmpty(db *mongo.Database) error {
	if db == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	count, err := db.Collection("sliders").CountDocuments(ctx, bson.M{})
	if err != nil || count > 0 {
		return err
	}

	defaults := []struct {
		Title      string
		File       string
		TargetType string
	}{
		{"Haftanın Süper Fırsatları", "slider9.png", models.SliderTargetCampaign},
		{"Günün İndirimli Ürünleri", "slider7.png", models.SliderTargetCampaign},
		{"Taze Market Seçkisi", "slider4.png", models.SliderTargetCampaign},
		{"Hızlı Kapıda Teslimat", "slider5.png", models.SliderTargetCampaign},
		{"Temel Gıda Fırsatları", "slider6.png", models.SliderTargetCampaign},
		{"Avantajlı Market Sepeti", "slider8.png", models.SliderTargetCampaign},
	}

	now := time.Now().UTC()
	docs := make([]interface{}, 0, len(defaults))
	uploadRoot := resolveUploadRootDir()
	for idx, d := range defaults {
		relPath := path.Join("uploads", "sliders", d.File)
		if _, statErr := os.Stat(filepath.Join(uploadRoot, relPath)); statErr != nil {
			continue
		}
		docs = append(docs, models.Slider{
			ID:          primitive.NewObjectID(),
			Title:       d.Title,
			ImagePath:   relPath,
			ImageURL:    "/public/" + relPath,
			ImageWidth:  defaultSliderWidth,
			ImageHeight: defaultSliderHeight,
			AspectRatio: defaultSliderAspectRatio,
			TargetType:  d.TargetType,
			TargetLabel: "Kampanyalar",
			SortOrder:   idx + 1,
			IsActive:    true,
			CreatedAt:   now,
			UpdatedAt:   now,
		})
	}

	if len(docs) == 0 {
		return nil
	}
	if _, err := db.Collection("sliders").InsertMany(ctx, docs); err != nil {
		log.Printf("SeedDefaultSlidersIfEmpty warning: %v", err)
		return err
	}
	return nil
}

// GetPublicSliders returns active, currently scheduled sliders sorted by sortOrder ASC.
// GET /sliders
func GetPublicSliders(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		const route = "GET /sliders"
		defer handlePanic(c, route)

		if err := ensureDBConnection(c.Request.Context(), db); err != nil {
			respondWithError(c, http.StatusServiceUnavailable, route, "database unavailable")
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		now := time.Now().UTC()
		filter := bson.M{
			"isActive": true,
			"$and": []bson.M{
				{
					"$or": []bson.M{
						{"startsAt": bson.M{"$exists": false}},
						{"startsAt": nil},
						{"startsAt": bson.M{"$lte": now}},
					},
				},
				{
					"$or": []bson.M{
						{"endsAt": bson.M{"$exists": false}},
						{"endsAt": nil},
						{"endsAt": bson.M{"$gte": now}},
					},
				},
			},
		}

		opts := options.Find().SetSort(bson.D{{Key: "sortOrder", Value: 1}, {Key: "createdAt", Value: -1}})
		cursor, err := db.Collection("sliders").Find(ctx, filter, opts)
		if err != nil {
			respondWithError(c, http.StatusInternalServerError, route, "db error")
			return
		}
		defer cursor.Close(ctx)

		sliders := make([]models.Slider, 0)
		if err := cursor.All(ctx, &sliders); err != nil {
			respondWithError(c, http.StatusInternalServerError, route, "decode error")
			return
		}

		for i := range sliders {
			sliders[i].ImageURL = sliderImageURL(sliders[i])
			if sliders[i].AspectRatio <= 0 {
				sliders[i].AspectRatio = defaultSliderAspectRatio
			}
		}

		c.JSON(http.StatusOK, gin.H{
			"data":  sliders,
			"total": len(sliders),
		})
	}
}

// AdminListSliders returns all sliders (including inactive, scheduled, expired) ordered by sortOrder ASC.
func AdminListSliders(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		const route = "GET /admin/api/sliders"
		defer handlePanic(c, route)

		if err := ensureDBConnection(c.Request.Context(), db); err != nil {
			respondWithError(c, http.StatusServiceUnavailable, route, "database unavailable")
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		opts := options.Find().SetSort(bson.D{{Key: "sortOrder", Value: 1}, {Key: "createdAt", Value: -1}})
		cursor, err := db.Collection("sliders").Find(ctx, bson.M{}, opts)
		if err != nil {
			respondWithError(c, http.StatusInternalServerError, route, "db error")
			return
		}
		defer cursor.Close(ctx)

		sliders := make([]models.Slider, 0)
		if err := cursor.All(ctx, &sliders); err != nil {
			respondWithError(c, http.StatusInternalServerError, route, "decode error")
			return
		}

		now := time.Now().UTC()
		enriched := make([]gin.H, 0, len(sliders))
		for _, s := range sliders {
			s.ImageURL = sliderImageURL(s)
			if s.AspectRatio <= 0 {
				s.AspectRatio = defaultSliderAspectRatio
			}
			scheduleState := "active"
			if !s.IsActive {
				scheduleState = "inactive"
			} else if s.StartsAt != nil && s.StartsAt.After(now) {
				scheduleState = "scheduled"
			} else if s.EndsAt != nil && s.EndsAt.Before(now) {
				scheduleState = "expired"
			}
			enriched = append(enriched, gin.H{
				"id":            s.ID.Hex(),
				"title":         s.Title,
				"subtitle":      s.Subtitle,
				"imagePath":     s.ImagePath,
				"imageUrl":      s.ImageURL,
				"imageWidth":    s.ImageWidth,
				"imageHeight":   s.ImageHeight,
				"aspectRatio":   s.AspectRatio,
				"targetType":    s.TargetType,
				"targetId":      s.TargetID,
				"targetLabel":   s.TargetLabel,
				"sortOrder":     s.SortOrder,
				"isActive":      s.IsActive,
				"startsAt":      s.StartsAt,
				"endsAt":        s.EndsAt,
				"scheduleState": scheduleState,
				"createdAt":     s.CreatedAt,
				"updatedAt":     s.UpdatedAt,
			})
		}

		c.JSON(http.StatusOK, gin.H{
			"data":  enriched,
			"total": len(enriched),
		})
	}
}

type sliderJSONInput struct {
	Title       string  `json:"title"`
	Subtitle    string  `json:"subtitle"`
	ImagePath   string  `json:"imagePath"`
	ImageURL    string  `json:"imageUrl"`
	ImageWidth  int     `json:"imageWidth"`
	ImageHeight int     `json:"imageHeight"`
	TargetType  string  `json:"targetType"`
	TargetID    string  `json:"targetId"`
	TargetLabel string  `json:"targetLabel"`
	SortOrder   *int    `json:"sortOrder"`
	IsActive    *bool   `json:"isActive"`
	StartsAt    string  `json:"startsAt"`
	EndsAt      string  `json:"endsAt"`
}

func parseSliderRequest(c *gin.Context, isCreate bool) (sliderJSONInput, *savedSliderImage, error) {
	ct := strings.ToLower(c.GetHeader("Content-Type"))
	if strings.HasPrefix(ct, "multipart/form-data") {
		if err := c.Request.ParseMultipartForm(16 << 20); err != nil {
			return sliderJSONInput{}, nil, fmt.Errorf("multipart form okunamadı")
		}
		var in sliderJSONInput
		in.Title = strings.TrimSpace(c.PostForm("title"))
		in.Subtitle = strings.TrimSpace(c.PostForm("subtitle"))
		in.ImagePath = strings.TrimSpace(c.PostForm("imagePath"))
		in.ImageURL = strings.TrimSpace(c.PostForm("imageUrl"))
		in.TargetType = strings.TrimSpace(c.PostForm("targetType"))
		in.TargetID = strings.TrimSpace(c.PostForm("targetId"))
		in.TargetLabel = strings.TrimSpace(c.PostForm("targetLabel"))
		in.StartsAt = strings.TrimSpace(c.PostForm("startsAt"))
		in.EndsAt = strings.TrimSpace(c.PostForm("endsAt"))
		if rawOrder, ok := c.GetPostForm("sortOrder"); ok && strings.TrimSpace(rawOrder) != "" {
			ord, err := strconv.Atoi(strings.TrimSpace(rawOrder))
			if err != nil {
				return sliderJSONInput{}, nil, fmt.Errorf("sıralama sayısal olmalıdır")
			}
			in.SortOrder = &ord
		}
		if rawActive, ok := c.GetPostForm("isActive"); ok && strings.TrimSpace(rawActive) != "" {
			b, err := parseBoolValue(rawActive)
			if err != nil {
				return sliderJSONInput{}, nil, fmt.Errorf("aktiflik değeri geçersiz")
			}
			in.IsActive = &b
		}
		file, err := c.FormFile("image")
		if err == nil && file != nil {
			saved, saveErr := saveValidatedSliderImage(file)
			if saveErr != nil {
				return sliderJSONInput{}, nil, saveErr
			}
			return in, &saved, nil
		}
		if isCreate && in.ImagePath == "" && in.ImageURL == "" {
			return sliderJSONInput{}, nil, fmt.Errorf("slider görseli zorunludur")
		}
		return in, nil, nil
	}

	var in sliderJSONInput
	if err := c.ShouldBindJSON(&in); err != nil {
		return sliderJSONInput{}, nil, fmt.Errorf("geçersiz JSON gövdesi")
	}
	return in, nil, nil
}

// AdminCreateSlider creates a new slider/banner entry.
func AdminCreateSlider(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		const route = "POST /admin/api/sliders"
		defer handlePanic(c, route)

		if err := ensureDBConnection(c.Request.Context(), db); err != nil {
			respondWithError(c, http.StatusServiceUnavailable, route, "database unavailable")
			return
		}

		in, uploaded, err := parseSliderRequest(c, true)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}

		title := strings.TrimSpace(in.Title)
		if title == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "slider başlığı zorunludur"})
			return
		}

		targetType, err := normalizeSliderTargetType(in.TargetType)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}

		startsAt, err := parseOptionalTime(in.StartsAt)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "yayın başlangıç tarihi geçersiz"})
			return
		}
		endsAt, err := parseOptionalTime(in.EndsAt)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "yayın bitiş tarihi geçersiz"})
			return
		}
		if startsAt != nil && endsAt != nil && endsAt.Before(*startsAt) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "yayın bitiş tarihi başlangıç tarihinden önce olamaz"})
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		sortOrder := 1
		if in.SortOrder != nil {
			sortOrder = *in.SortOrder
		} else {
			count, _ := db.Collection("sliders").CountDocuments(ctx, bson.M{})
			sortOrder = int(count) + 1
		}

		isActive := true
		if in.IsActive != nil {
			isActive = *in.IsActive
		}

		now := time.Now().UTC()
		slider := models.Slider{
			ID:          primitive.NewObjectID(),
			Title:       title,
			Subtitle:    strings.TrimSpace(in.Subtitle),
			ImageWidth:  defaultSliderWidth,
			ImageHeight: defaultSliderHeight,
			AspectRatio: defaultSliderAspectRatio,
			TargetType:  targetType,
			TargetID:    strings.TrimSpace(in.TargetID),
			TargetLabel: strings.TrimSpace(in.TargetLabel),
			SortOrder:   sortOrder,
			IsActive:    isActive,
			StartsAt:    startsAt,
			EndsAt:      endsAt,
			CreatedAt:   now,
			UpdatedAt:   now,
		}

		if uploaded != nil {
			slider.ImagePath = uploaded.ImagePath
			slider.ImageWidth = uploaded.Width
			slider.ImageHeight = uploaded.Height
			slider.AspectRatio = uploaded.AspectRatio
		} else {
			cleanPath := sanitizeSliderImagePath(in.ImagePath)
			if cleanPath != "" {
				slider.ImagePath = cleanPath
			} else if strings.HasPrefix(strings.TrimSpace(in.ImageURL), "http://") ||
				strings.HasPrefix(strings.TrimSpace(in.ImageURL), "https://") ||
				strings.HasPrefix(strings.TrimSpace(in.ImageURL), "/public/") {
				slider.ImageURL = strings.TrimSpace(in.ImageURL)
				slider.ImagePath = strings.TrimPrefix(strings.TrimSpace(in.ImageURL), "/public/")
			}
			if in.ImageWidth > 0 && in.ImageHeight > 0 {
				slider.ImageWidth = in.ImageWidth
				slider.ImageHeight = in.ImageHeight
				slider.AspectRatio = float64(in.ImageWidth) / float64(in.ImageHeight)
			}
		}

		if slider.ImagePath == "" && slider.ImageURL == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "slider görseli zorunludur"})
			return
		}
		slider.ImageURL = sliderImageURL(slider)

		if _, err := db.Collection("sliders").InsertOne(ctx, slider); err != nil {
			respondWithError(c, http.StatusInternalServerError, route, "db error")
			return
		}

		c.JSON(http.StatusCreated, gin.H{"data": slider, "message": "slider oluşturuldu"})
	}
}

// AdminUpdateSlider updates an existing slider.
func AdminUpdateSlider(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		const route = "PUT /admin/api/sliders/:id"
		defer handlePanic(c, route)

		if err := ensureDBConnection(c.Request.Context(), db); err != nil {
			respondWithError(c, http.StatusServiceUnavailable, route, "database unavailable")
			return
		}

		id, err := primitive.ObjectIDFromHex(strings.TrimSpace(c.Param("id")))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "geçersiz slider ID"})
			return
		}

		in, uploaded, err := parseSliderRequest(c, false)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		var existing models.Slider
		if err := db.Collection("sliders").FindOne(ctx, bson.M{"_id": id}).Decode(&existing); err != nil {
			if err == mongo.ErrNoDocuments {
				c.JSON(http.StatusNotFound, gin.H{"error": "slider bulunamadı"})
				return
			}
			respondWithError(c, http.StatusInternalServerError, route, "db error")
			return
		}

		setFields := bson.M{"updatedAt": time.Now().UTC()}
		unsetFields := bson.M{}

		if t := strings.TrimSpace(in.Title); t != "" {
			setFields["title"] = t
		}
		setFields["subtitle"] = strings.TrimSpace(in.Subtitle)

		if strings.TrimSpace(in.TargetType) != "" {
			tt, ttErr := normalizeSliderTargetType(in.TargetType)
			if ttErr != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": ttErr.Error()})
				return
			}
			setFields["targetType"] = tt
		}
		setFields["targetId"] = strings.TrimSpace(in.TargetID)
		setFields["targetLabel"] = strings.TrimSpace(in.TargetLabel)

		if in.SortOrder != nil {
			setFields["sortOrder"] = *in.SortOrder
		}
		if in.IsActive != nil {
			setFields["isActive"] = *in.IsActive
		}

		startsAt, err := parseOptionalTime(in.StartsAt)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "yayın başlangıç tarihi geçersiz"})
			return
		}
		endsAt, err := parseOptionalTime(in.EndsAt)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "yayın bitiş tarihi geçersiz"})
			return
		}
		if startsAt != nil && endsAt != nil && endsAt.Before(*startsAt) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "yayın bitiş tarihi başlangıç tarihinden önce olamaz"})
			return
		}
		if startsAt != nil {
			setFields["startsAt"] = *startsAt
		} else {
			unsetFields["startsAt"] = ""
		}
		if endsAt != nil {
			setFields["endsAt"] = *endsAt
		} else {
			unsetFields["endsAt"] = ""
		}

		if uploaded != nil {
			setFields["imagePath"] = uploaded.ImagePath
			setFields["imageUrl"] = "/public/" + uploaded.ImagePath
			setFields["imageWidth"] = uploaded.Width
			setFields["imageHeight"] = uploaded.Height
			setFields["aspectRatio"] = uploaded.AspectRatio
		} else if cleanPath := sanitizeSliderImagePath(in.ImagePath); cleanPath != "" {
			setFields["imagePath"] = cleanPath
			setFields["imageUrl"] = sliderImageURL(models.Slider{ImagePath: cleanPath})
		}

		updateDoc := bson.M{"$set": setFields}
		if len(unsetFields) > 0 {
			updateDoc["$unset"] = unsetFields
		}

		var updated models.Slider
		err = db.Collection("sliders").FindOneAndUpdate(
			ctx,
			bson.M{"_id": id},
			updateDoc,
			options.FindOneAndUpdate().SetReturnDocument(options.After),
		).Decode(&updated)
		if err != nil {
			respondWithError(c, http.StatusInternalServerError, route, "db error")
			return
		}
		updated.ImageURL = sliderImageURL(updated)

		c.JSON(http.StatusOK, gin.H{"data": updated, "message": "slider güncellendi"})
	}
}

// AdminToggleSliderStatus activates or deactivates a slider.
func AdminToggleSliderStatus(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		const route = "PATCH /admin/api/sliders/:id/status"
		defer handlePanic(c, route)

		if err := ensureDBConnection(c.Request.Context(), db); err != nil {
			respondWithError(c, http.StatusServiceUnavailable, route, "database unavailable")
			return
		}

		id, err := primitive.ObjectIDFromHex(strings.TrimSpace(c.Param("id")))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "geçersiz slider ID"})
			return
		}

		var body struct {
			IsActive bool `json:"isActive"`
		}
		if err := c.ShouldBindJSON(&body); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "geçersiz istek gövdesi"})
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		var updated models.Slider
		err = db.Collection("sliders").FindOneAndUpdate(
			ctx,
			bson.M{"_id": id},
			bson.M{"$set": bson.M{"isActive": body.IsActive, "updatedAt": time.Now().UTC()}},
			options.FindOneAndUpdate().SetReturnDocument(options.After),
		).Decode(&updated)
		if err == mongo.ErrNoDocuments {
			c.JSON(http.StatusNotFound, gin.H{"error": "slider bulunamadı"})
			return
		}
		if err != nil {
			respondWithError(c, http.StatusInternalServerError, route, "db error")
			return
		}
		updated.ImageURL = sliderImageURL(updated)
		c.JSON(http.StatusOK, gin.H{"data": updated})
	}
}

// AdminReorderSliders updates sortOrder for multiple sliders in one request.
func AdminReorderSliders(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		const route = "PATCH /admin/api/sliders/reorder"
		defer handlePanic(c, route)

		if err := ensureDBConnection(c.Request.Context(), db); err != nil {
			respondWithError(c, http.StatusServiceUnavailable, route, "database unavailable")
			return
		}

		var body struct {
			OrderedIDs []string `json:"orderedIds"`
			Items      []struct {
				ID        string `json:"id"`
				SortOrder int    `json:"sortOrder"`
			} `json:"items"`
		}
		if err := c.ShouldBindJSON(&body); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "geçersiz sıralama isteği"})
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		now := time.Now().UTC()
		if len(body.OrderedIDs) > 0 {
			for idx, rawID := range body.OrderedIDs {
				oid, err := primitive.ObjectIDFromHex(strings.TrimSpace(rawID))
				if err != nil {
					c.JSON(http.StatusBadRequest, gin.H{"error": "geçersiz slider ID: " + rawID})
					return
				}
				_, err = db.Collection("sliders").UpdateOne(
					ctx,
					bson.M{"_id": oid},
					bson.M{"$set": bson.M{"sortOrder": idx + 1, "updatedAt": now}},
				)
				if err != nil {
					respondWithError(c, http.StatusInternalServerError, route, "db error")
					return
				}
			}
		} else if len(body.Items) > 0 {
			for _, item := range body.Items {
				oid, err := primitive.ObjectIDFromHex(strings.TrimSpace(item.ID))
				if err != nil {
					c.JSON(http.StatusBadRequest, gin.H{"error": "geçersiz slider ID: " + item.ID})
					return
				}
				_, err = db.Collection("sliders").UpdateOne(
					ctx,
					bson.M{"_id": oid},
					bson.M{"$set": bson.M{"sortOrder": item.SortOrder, "updatedAt": now}},
				)
				if err != nil {
					respondWithError(c, http.StatusInternalServerError, route, "db error")
					return
				}
			}
		} else {
			c.JSON(http.StatusBadRequest, gin.H{"error": "sıralanacak slider listesi boş"})
			return
		}

		c.JSON(http.StatusOK, gin.H{"message": "slider sıralaması güncellendi"})
	}
}

// AdminDeleteSlider deletes a slider document.
func AdminDeleteSlider(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		const route = "DELETE /admin/api/sliders/:id"
		defer handlePanic(c, route)

		if err := ensureDBConnection(c.Request.Context(), db); err != nil {
			respondWithError(c, http.StatusServiceUnavailable, route, "database unavailable")
			return
		}

		id, err := primitive.ObjectIDFromHex(strings.TrimSpace(c.Param("id")))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "geçersiz slider ID"})
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		res, err := db.Collection("sliders").DeleteOne(ctx, bson.M{"_id": id})
		if err != nil {
			respondWithError(c, http.StatusInternalServerError, route, "db error")
			return
		}
		if res.DeletedCount == 0 {
			c.JSON(http.StatusNotFound, gin.H{"error": "slider bulunamadı"})
			return
		}

		c.JSON(http.StatusOK, gin.H{"message": "slider silindi", "id": id.Hex()})
	}
}

package handlers

import (
	"context"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"

	"backend/internal/models"
)

// PricingConflictPolicy documents the deterministic conflict resolution rules enforced by backend pricing:
//  1. All calculations use integer kuruş (1 TL = 100 kuruş) to prevent IEEE-754 floating point drift.
//  2. Item level: Product's existing salePrice is compared against active item-scoped campaigns
//     (product_discount, category_discount, multi_product, scoped happy_hour).
//     Highest priority wins; ties are broken by largest kuruş discount (best customer price).
//     By default (stackable=false), item-level campaigns do not double-stack on top of salePrice.
//  3. Cart level: Active cart-scoped monetary campaigns (cart_threshold, percentage, fixed_amount,
//     cart-scoped happy_hour) are evaluated on the post-item subtotal. Highest priority wins;
//     ties are broken by largest kuruş discount.
//  4. Delivery level: An active free_delivery campaign can apply alongside one monetary campaign.
//  5. Client-provided prices, discounts, and totals are NEVER trusted.
const PricingConflictPolicy = "highest_priority_then_max_discount_non_stacking"

type pricedLineInput struct {
	Product  models.Product
	Quantity int
}

type pricedLineResult struct {
	Product           models.Product
	Quantity          int
	BaseUnitKurus     int64
	FinalUnitKurus    int64
	LineBaseKurus     int64
	LineTotalKurus    int64
	SaleDiscountKurus int64
	CampDiscountKurus int64
	AppliedCampaign   *models.AppliedCampaignRecord
}

type cartPricingResult struct {
	Lines                 []pricedLineResult
	SubtotalKurus         int64
	SaleDiscountKurus     int64
	ItemCampaignKurus     int64
	CartCampaignKurus     int64
	CampaignDiscountKurus int64
	TotalDiscountKurus    int64
	DeliveryFeeKurus      int64
	FreeDelivery          bool
	FinalTotalKurus       int64
	AppliedCampaigns      []models.AppliedCampaignRecord
}

func toKurusNonNegative(amount float64) int64 {
	if math.IsNaN(amount) || math.IsInf(amount, 0) || amount <= 0 {
		return 0
	}
	return int64(math.Round(amount * 100))
}

func parseHHMMMinutes(hhmm string) (int, bool) {
	parts := strings.Split(strings.TrimSpace(hhmm), ":")
	if len(parts) != 2 {
		return 0, false
	}
	h, err1 := strconv.Atoi(parts[0])
	m, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, false
	}
	return h*60 + m, true
}

func isCampaignActiveAt(c models.Campaign, now time.Time) bool {
	if !c.IsActive {
		return false
	}
	utcNow := now.UTC()
	if c.StartsAt != nil && utcNow.Before(c.StartsAt.UTC()) {
		return false
	}
	if c.EndsAt != nil && utcNow.After(c.EndsAt.UTC()) {
		return false
	}

	// Time-of-day window check (happy_hour or any campaign with startHour & endHour)
	if strings.TrimSpace(c.StartHour) != "" && strings.TrimSpace(c.EndHour) != "" {
		startMin, ok1 := parseHHMMMinutes(c.StartHour)
		endMin, ok2 := parseHHMMMinutes(c.EndHour)
		if !ok1 || !ok2 {
			return false
		}
		loc, err := time.LoadLocation("Europe/Istanbul")
		if err != nil {
			loc = time.FixedZone("TRT", 3*3600)
		}
		localNow := now.In(loc)
		curMin := localNow.Hour()*60 + localNow.Minute()
		if startMin <= endMin {
			if curMin < startMin || curMin >= endMin {
				return false
			}
		} else {
			// Overnight window (e.g. 22:00 -> 04:00)
			if curMin < startMin && curMin >= endMin {
				return false
			}
		}
	}
	return true
}

func isItemScopedCampaign(c models.Campaign) bool {
	switch c.Type {
	case models.CampaignTypeProductDiscount, models.CampaignTypeCategoryDiscount, models.CampaignTypeMultiProduct:
		return true
	case models.CampaignTypeHappyHour:
		return len(c.ProductIDs) > 0 || len(c.CategoryIDs) > 0
	default:
		return false
	}
}

func isCartMonetaryCampaign(c models.Campaign) bool {
	if c.DiscountType == models.DiscountTypeFreeDelivery || c.Type == models.CampaignTypeFreeDelivery {
		return false
	}
	switch c.Type {
	case models.CampaignTypeCartThreshold, models.CampaignTypePercentage, models.CampaignTypeFixedAmount:
		return true
	case models.CampaignTypeHappyHour:
		return len(c.ProductIDs) == 0 && len(c.CategoryIDs) == 0
	default:
		return false
	}
}

func campaignMatchesProduct(c models.Campaign, product models.Product) bool {
	if len(c.ProductIDs) == 0 && len(c.CategoryIDs) == 0 {
		// Product/category campaigns without targets do not match blindly unless global
		return c.Type == models.CampaignTypePercentage || c.Type == models.CampaignTypeFixedAmount || c.Type == models.CampaignTypeHappyHour
	}
	pid := product.ID.Hex()
	for _, targetPID := range c.ProductIDs {
		if strings.EqualFold(strings.TrimSpace(targetPID), pid) {
			return true
		}
	}
	for _, targetCat := range c.CategoryIDs {
		tNorm := strings.ToLower(strings.TrimSpace(targetCat))
		if tNorm == "" {
			continue
		}
		for _, pCat := range product.Category {
			if strings.ToLower(strings.TrimSpace(pCat)) == tNorm {
				return true
			}
		}
	}
	return false
}

func computeDiscountKurus(baseKurus int64, discountType string, discountValue float64, maxDiscountAmount float64) int64 {
	if baseKurus <= 0 || discountValue <= 0 {
		return 0
	}
	var disc int64
	switch discountType {
	case models.DiscountTypePercentage:
		pct := discountValue
		if pct > 100 {
			pct = 100
		}
		disc = int64(math.Round(float64(baseKurus) * pct / 100.0))
	case models.DiscountTypeFixedAmount:
		disc = toKurusNonNegative(discountValue)
	default:
		return 0
	}

	if maxDiscountAmount > 0 {
		maxKurus := toKurusNonNegative(maxDiscountAmount)
		if disc > maxKurus {
			disc = maxKurus
		}
	}
	if disc > baseKurus {
		disc = baseKurus
	}
	if disc < 0 {
		disc = 0
	}
	return disc
}

func fetchActiveCampaigns(ctx context.Context, db *mongo.Database, now time.Time) ([]models.Campaign, error) {
	if db == nil {
		return nil, nil
	}
	cursor, err := db.Collection("campaigns").Find(ctx, bson.M{"isActive": true})
	if err != nil {
		return nil, err
	}
	defer cursor.Close(ctx)

	var all []models.Campaign
	if err := cursor.All(ctx, &all); err != nil {
		return nil, err
	}

	active := make([]models.Campaign, 0, len(all))
	for _, c := range all {
		if isCampaignActiveAt(c, now) {
			active = append(active, c)
		}
	}
	sort.SliceStable(active, func(i, j int) bool {
		if active[i].Priority != active[j].Priority {
			return active[i].Priority > active[j].Priority
		}
		return active[i].CreatedAt.Before(active[j].CreatedAt)
	})
	return active, nil
}

// evaluateCartPricing computes authoritative kuruş-level pricing for a set of catalog items and active campaigns.
func evaluateCartPricing(items []pricedLineInput, activeCampaigns []models.Campaign, now time.Time) cartPricingResult {
	res := cartPricingResult{
		Lines:            make([]pricedLineResult, 0, len(items)),
		AppliedCampaigns: make([]models.AppliedCampaignRecord, 0),
	}

	// Track aggregated campaign discount by campaign ID for order summary
	appliedByID := make(map[string]*models.AppliedCampaignRecord)
	appliedOrder := make([]string, 0)

	// 1. Item-level pricing (existing salePrice + best item-scoped campaign)
	for _, item := range items {
		baseKurus, err := toKurus(item.Product.Price)
		if err != nil {
			continue
		}
		qty64 := int64(item.Quantity)
		lineBaseKurus := baseKurus * qty64

		// Existing product sale discount
		saleUnitKurus := baseKurus
		saleDiscLineKurus := int64(0)
		if item.Product.SaleEnabled {
			if sk, sErr := toKurus(item.Product.SalePrice); sErr == nil && sk < baseKurus {
				saleUnitKurus = sk
				saleDiscLineKurus = (baseKurus - sk) * qty64
			}
		}

		// Evaluate all active item-scoped campaigns matching this product
		var bestCamp *models.Campaign
		bestCampPriority := math.MinInt
		bestCampDiscLine := int64(0)

		for idx := range activeCampaigns {
			c := activeCampaigns[idx]
			if !isItemScopedCampaign(c) || !isCampaignActiveAt(c, now) {
				continue
			}
			if !campaignMatchesProduct(c, item.Product) {
				continue
			}
			minQty := c.MinQuantity
			if c.Type == models.CampaignTypeMultiProduct && minQty <= 1 {
				minQty = 2
			}
			if minQty > 0 && item.Quantity < minQty {
				continue
			}

			var discLine int64
			calcBase := lineBaseKurus
			if c.Stackable && saleDiscLineKurus > 0 {
				calcBase = saleUnitKurus * qty64
			}
			if c.DiscountType == models.DiscountTypeFixedAmount {
				// Fixed amount per unit for product/category discounts, or total for multi_product
				if c.Type == models.CampaignTypeMultiProduct {
					discLine = computeDiscountKurus(calcBase, c.DiscountType, c.DiscountValue, c.MaxDiscountAmount)
				} else {
					perUnit := computeDiscountKurus(baseKurus, c.DiscountType, c.DiscountValue, c.MaxDiscountAmount)
					discLine = perUnit * qty64
					if c.MaxDiscountAmount > 0 {
						maxK := toKurusNonNegative(c.MaxDiscountAmount)
						if discLine > maxK {
							discLine = maxK
						}
					}
				}
			} else {
				discLine = computeDiscountKurus(calcBase, c.DiscountType, c.DiscountValue, c.MaxDiscountAmount)
			}

			if discLine <= 0 {
				continue
			}
			if bestCamp == nil || c.Priority > bestCampPriority || (c.Priority == bestCampPriority && discLine > bestCampDiscLine) {
				cCopy := c
				bestCamp = &cCopy
				bestCampPriority = c.Priority
				bestCampDiscLine = discLine
			}
		}

		lineSaleDisc := saleDiscLineKurus
		lineCampDisc := int64(0)
		var lineApplied *models.AppliedCampaignRecord

		if bestCamp != nil {
			if bestCamp.Stackable && saleDiscLineKurus > 0 {
				// Stack on top of existing salePrice
				lineCampDisc = bestCampDiscLine
			} else if bestCampDiscLine > saleDiscLineKurus {
				// Non-stackable: best single discount wins over salePrice
				lineSaleDisc = 0
				lineCampDisc = bestCampDiscLine
			}
			if lineCampDisc > 0 {
				rec := models.AppliedCampaignRecord{
					CampaignID:     bestCamp.ID.Hex(),
					Name:           bestCamp.Name,
					Type:           bestCamp.Type,
					Scope:          "item",
					DiscountAmount: fromKurus(lineCampDisc),
				}
				lineApplied = &rec
				if existing, ok := appliedByID[rec.CampaignID]; ok {
					existing.DiscountAmount = fromKurus(toKurusNonNegative(existing.DiscountAmount) + lineCampDisc)
				} else {
					copyRec := rec
					appliedByID[rec.CampaignID] = &copyRec
					appliedOrder = append(appliedOrder, rec.CampaignID)
				}
			}
		}

		lineTotalKurus := lineBaseKurus - lineSaleDisc - lineCampDisc
		if lineTotalKurus < 0 {
			lineTotalKurus = 0
		}
		finalUnitKurus := baseKurus
		if qty64 > 0 {
			finalUnitKurus = int64(math.Round(float64(lineTotalKurus) / float64(qty64)))
		}

		res.SubtotalKurus += lineBaseKurus
		res.SaleDiscountKurus += lineSaleDisc
		res.ItemCampaignKurus += lineCampDisc

		res.Lines = append(res.Lines, pricedLineResult{
			Product:           item.Product,
			Quantity:          item.Quantity,
			BaseUnitKurus:     baseKurus,
			FinalUnitKurus:    finalUnitKurus,
			LineBaseKurus:     lineBaseKurus,
			LineTotalKurus:    lineTotalKurus,
			SaleDiscountKurus: lineSaleDisc,
			CampDiscountKurus: lineCampDisc,
			AppliedCampaign:   lineApplied,
		})
	}

	postItemSubtotalKurus := res.SubtotalKurus - res.SaleDiscountKurus - res.ItemCampaignKurus
	if postItemSubtotalKurus < 0 {
		postItemSubtotalKurus = 0
	}

	// 2. Cart-level monetary campaign (highest priority wins, ties broken by max discount)
	var bestCartCamp *models.Campaign
	bestCartPriority := math.MinInt
	bestCartDisc := int64(0)

	for idx := range activeCampaigns {
		c := activeCampaigns[idx]
		if !isCartMonetaryCampaign(c) || !isCampaignActiveAt(c, now) {
			continue
		}
		if c.MinCartAmount > 0 && postItemSubtotalKurus < toKurusNonNegative(c.MinCartAmount) {
			continue
		}
		eligibleKurus := postItemSubtotalKurus
		if len(c.ProductIDs) > 0 || len(c.CategoryIDs) > 0 {
			eligibleKurus = 0
			for _, l := range res.Lines {
				if campaignMatchesProduct(c, l.Product) {
					eligibleKurus += l.LineTotalKurus
				}
			}
			if eligibleKurus <= 0 {
				continue
			}
		}
		disc := computeDiscountKurus(eligibleKurus, c.DiscountType, c.DiscountValue, c.MaxDiscountAmount)
		if disc <= 0 {
			continue
		}
		if bestCartCamp == nil || c.Priority > bestCartPriority || (c.Priority == bestCartPriority && disc > bestCartDisc) {
			cCopy := c
			bestCartCamp = &cCopy
			bestCartPriority = c.Priority
			bestCartDisc = disc
		}
	}

	if bestCartCamp != nil && bestCartDisc > 0 {
		res.CartCampaignKurus = bestCartDisc
		rec := models.AppliedCampaignRecord{
			CampaignID:     bestCartCamp.ID.Hex(),
			Name:           bestCartCamp.Name,
			Type:           bestCartCamp.Type,
			Scope:          "cart",
			DiscountAmount: fromKurus(bestCartDisc),
		}
		appliedByID[rec.CampaignID] = &rec
		appliedOrder = append(appliedOrder, rec.CampaignID)
	}

	// 3. Free delivery campaign evaluation
	for idx := range activeCampaigns {
		c := activeCampaigns[idx]
		if c.Type != models.CampaignTypeFreeDelivery && c.DiscountType != models.DiscountTypeFreeDelivery {
			continue
		}
		if !isCampaignActiveAt(c, now) {
			continue
		}
		if c.MinCartAmount > 0 && postItemSubtotalKurus < toKurusNonNegative(c.MinCartAmount) {
			continue
		}
		res.FreeDelivery = true
		res.DeliveryFeeKurus = 0
		rec := models.AppliedCampaignRecord{
			CampaignID:   c.ID.Hex(),
			Name:         c.Name,
			Type:         c.Type,
			Scope:        "delivery",
			FreeDelivery: true,
		}
		if _, exists := appliedByID[rec.CampaignID]; !exists {
			appliedByID[rec.CampaignID] = &rec
			appliedOrder = append(appliedOrder, rec.CampaignID)
		}
		break
	}

	res.CampaignDiscountKurus = res.ItemCampaignKurus + res.CartCampaignKurus
	res.TotalDiscountKurus = res.SaleDiscountKurus + res.CampaignDiscountKurus
	res.FinalTotalKurus = res.SubtotalKurus - res.TotalDiscountKurus
	if res.FinalTotalKurus < 0 {
		res.FinalTotalKurus = 0
	}

	for _, id := range appliedOrder {
		if rec, ok := appliedByID[id]; ok {
			res.AppliedCampaigns = append(res.AppliedCampaigns, *rec)
		}
	}

	return res
}

// previewCouponForCart is wired by coupon engine (FAZ 04.4); stubbed until coupon engine overrides/provides it.
var couponPreviewHook func(ctx context.Context, db *mongo.Database, code string, userID *primitive.ObjectID, pricing cartPricingResult, now time.Time) (int64, map[string]interface{}, error)

func previewCouponForCart(ctx context.Context, db *mongo.Database, code string, userID *primitive.ObjectID, pricing cartPricingResult, now time.Time) (int64, map[string]interface{}, error) {
	if couponPreviewHook == nil {
		return 0, nil, validationError{Message: "kupon modülü henüz etkin değil"}
	}
	return couponPreviewHook(ctx, db, code, userID, pricing, now)
}

// EnrichProductsWithCampaigns annotates catalog products with their best active item-level campaign
// while preserving backward-compatible price, saleEnabled, and salePrice fields.
func EnrichProductsWithCampaigns(ctx context.Context, db *mongo.Database, products []models.Product) {
	if db == nil || len(products) == 0 {
		return
	}
	now := time.Now().UTC()
	campaigns, err := fetchActiveCampaigns(ctx, db, now)
	if err != nil {
		return
	}

	for i := range products {
		p := &products[i]
		baseKurus, err := toKurus(p.Price)
		if err != nil {
			continue
		}
		eval := evaluateCartPricing([]pricedLineInput{{Product: *p, Quantity: 1}}, campaigns, now)
		if len(eval.Lines) == 0 {
			continue
		}
		line := eval.Lines[0]
		p.EffectivePrice = fromKurus(line.FinalUnitKurus)
		if line.FinalUnitKurus < baseKurus {
			p.DiscountPercent = int(math.Round(float64(baseKurus-line.FinalUnitKurus) / float64(baseKurus) * 100.0))
			p.IsOnSale = true
			if line.AppliedCampaign != nil {
				p.ActiveCampaignID = line.AppliedCampaign.CampaignID
				p.ActiveCampaignName = line.AppliedCampaign.Name
				p.IsCampaign = true
				// Also populate saleEnabled/salePrice for older clients if campaign beats existing salePrice
				if !p.SaleEnabled || line.FinalUnitKurus < toKurusNonNegative(p.SalePrice) {
					p.SaleEnabled = true
					p.SalePrice = p.EffectivePrice
				}
			}
		} else {
			p.EffectivePrice = p.Price
		}
	}
}

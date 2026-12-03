package handlers

import (
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"

	"backend/internal/models"
)

type salesSeriesBucket struct {
	PeriodKey            string  `json:"periodKey"`
	PeriodLabel          string  `json:"periodLabel"`
	TotalOrders          int     `json:"totalOrders"`
	CompletedOrders      int     `json:"completedOrders"`
	CancelledOrders      int     `json:"cancelledOrders"`
	CompletedOrderAmount float64 `json:"completedOrderAmount"`
	OpenOrderAmount      float64 `json:"openOrderAmount"`
}

type topProductMetric struct {
	ProductID   string  `json:"productId"`
	Name        string  `json:"name"`
	Quantity    int     `json:"quantity"`
	OrderCount  int     `json:"orderCount"`
	SalesAmount float64 `json:"salesAmount"`
}

type categorySalesMetric struct {
	Category    string  `json:"category"`
	Quantity    int     `json:"quantity"`
	SalesAmount float64 `json:"salesAmount"`
}

type campaignPerfMetric struct {
	CampaignID          string  `json:"campaignId"`
	Name                string  `json:"name"`
	Type                string  `json:"type"`
	OrdersApplied       int     `json:"ordersApplied"`
	TotalDiscountAmount float64 `json:"totalDiscountAmount"`
}

type couponPerfMetric struct {
	Code                string  `json:"code"`
	OrdersRedeemed      int     `json:"ordersRedeemed"`
	OrdersCancelled     int     `json:"ordersCancelled"`
	TotalDiscountAmount float64 `json:"totalDiscountAmount"`
}

type courierPerfMetric struct {
	CourierID          string  `json:"courierId"`
	CourierName        string  `json:"courierName"`
	DeliveredCount     int     `json:"deliveredCount"`
	FailedCount        int     `json:"failedCount"`
	ActiveCount        int     `json:"activeCount"`
	AvgDeliveryMinutes float64 `json:"avgDeliveryMinutes"`
}

type salesReportPayload struct {
	From                   string                `json:"from"`
	To                     string                `json:"to"`
	Granularity            string                `json:"granularity"`
	AccountingNote         string                `json:"accountingNote"`
	ProfitabilityAvailable bool                  `json:"profitabilityAvailable"`
	ProfitabilityNote      string                `json:"profitabilityNote"`
	Summary                gin.H                 `json:"summary"`
	Series                 []salesSeriesBucket   `json:"series"`
	TopProducts            []topProductMetric    `json:"topProducts"`
	CategorySales          []categorySalesMetric `json:"categorySales"`
	CampaignPerformance    []campaignPerfMetric  `json:"campaignPerformance"`
	CouponPerformance      []couponPerfMetric    `json:"couponPerformance"`
	CourierPerformance     []courierPerfMetric   `json:"courierPerformance"`
}

func resolveOrderEffectiveTotalKurus(o models.Order) int64 {
	if o.TotalPrice > 0 {
		return toKurusNonNegative(o.TotalPrice)
	}
	if o.Total > 0 {
		return toKurusNonNegative(o.Total)
	}
	// Legacy order fallback: sum items
	var sum int64
	for _, it := range o.Items {
		sum += resolveItemLineKurus(it)
	}
	return sum
}

func resolveItemLineKurus(it models.OrderItem) int64 {
	if it.TotalLinePrice > 0 {
		return toKurusNonNegative(it.TotalLinePrice)
	}
	unit := it.UnitPrice
	if unit <= 0 {
		unit = it.Price
	}
	return toKurusNonNegative(unit) * int64(it.Quantity)
}

func formatBucketKey(t time.Time, granularity string) (string, string) {
	loc, err := time.LoadLocation("Europe/Istanbul")
	if err != nil {
		loc = time.FixedZone("TRT", 3*3600)
	}
	lt := t.In(loc)
	switch granularity {
	case "monthly":
		key := lt.Format("2006-01")
		return key, key
	case "weekly":
		yr, wk := lt.ISOWeek()
		key := fmt.Sprintf("%04d-W%02d", yr, wk)
		return key, fmt.Sprintf("%d %d. Hafta", yr, wk)
	default:
		key := lt.Format("2006-01-02")
		return key, lt.Format("02.01.2006")
	}
}

func parseReportDateRange(fromRaw, toRaw string) (time.Time, time.Time, error) {
	now := time.Now().UTC()
	from := now.AddDate(0, 0, -30)
	to := now

	if strings.TrimSpace(fromRaw) != "" {
		parsed, err := parseOptionalTime(fromRaw)
		if err != nil || parsed == nil {
			return time.Time{}, time.Time{}, fmt.Errorf("başlangıç tarihi (from) geçersiz")
		}
		from = parsed.UTC()
	}
	if strings.TrimSpace(toRaw) != "" {
		parsed, err := parseOptionalTime(toRaw)
		if err != nil || parsed == nil {
			return time.Time{}, time.Time{}, fmt.Errorf("bitiş tarihi (to) geçersiz")
		}
		// If YYYY-MM-DD was provided without time, include full day until 23:59:59
		if len(strings.TrimSpace(toRaw)) == 10 {
			endOfDay := parsed.Add(23*time.Hour + 59*time.Minute + 59*time.Second)
			to = endOfDay.UTC()
		} else {
			to = parsed.UTC()
		}
	}
	if to.Before(from) {
		return time.Time{}, time.Time{}, fmt.Errorf("bitiş tarihi başlangıç tarihinden önce olamaz")
	}
	return from, to, nil
}

func buildSalesReport(ctx context.Context, db *mongo.Database, from, to time.Time, granularity string) (salesReportPayload, error) {
	gran := strings.ToLower(strings.TrimSpace(granularity))
	if gran != "daily" && gran != "weekly" && gran != "monthly" {
		gran = "daily"
	}

	// Load product -> category map for accurate category sales aggregation (including legacy orders)
	prodCategories := make(map[string][]string)
	pCursor, err := db.Collection("products").Find(ctx, bson.M{})
	if err == nil {
		var rawProds []bson.M
		if pCursor.All(ctx, &rawProds) == nil {
			for _, rp := range rawProds {
				if p, pErr := normalizeProductDocument(rp); pErr == nil {
					prodCategories[p.ID.Hex()] = []string(p.Category)
				}
			}
		}
		pCursor.Close(ctx)
	}

	// Load courier names
	courierNames := make(map[string]string)
	cCursor, err := db.Collection("couriers").Find(ctx, bson.M{})
	if err == nil {
		var couriers []models.Courier
		if cCursor.All(ctx, &couriers) == nil {
			for _, cr := range couriers {
				courierNames[cr.ID.Hex()] = cr.Name
			}
		}
		cCursor.Close(ctx)
	}

	orderFilter := bson.M{
		"createdAt": bson.M{
			"$gte": from,
			"$lte": to,
		},
	}
	cursor, err := db.Collection("orders").Find(ctx, orderFilter)
	if err != nil {
		return salesReportPayload{}, err
	}
	defer cursor.Close(ctx)

	var orders []models.Order
	if err := cursor.All(ctx, &orders); err != nil {
		return salesReportPayload{}, err
	}

	var (
		totalOrders           int
		completedOrders       int
		openOrders            int
		cancelledOrders       int
		failedOrders          int
		completedAmountKurus  int64
		openAmountKurus       int64
		cancelledAmountKurus  int64
		totalCampDiscKurus    int64
		totalCouponDiscKurus  int64
	)

	bucketsMap := make(map[string]*salesSeriesBucket)
	prodAgg := make(map[string]*struct {
		Name       string
		Qty        int
		Orders     int
		SalesKurus int64
	})
	catAgg := make(map[string]*struct {
		Qty        int
		SalesKurus int64
	})
	campAgg := make(map[string]*struct {
		Name      string
		Type      string
		Orders    int
		DiscKurus int64
	})
	couponAgg := make(map[string]*struct {
		Redeemed  int
		Cancelled int
		DiscKurus int64
	})
	courierAgg := make(map[string]*struct {
		Name            string
		Delivered       int
		Failed          int
		Active          int
		DurationSeconds float64
		DurationSamples int
	})

	for _, o := range orders {
		totalOrders++
		status := strings.ToLower(strings.TrimSpace(o.Status))
		amtKurus := resolveOrderEffectiveTotalKurus(o)

		bKey, bLabel := formatBucketKey(o.CreatedAt, gran)
		b, exists := bucketsMap[bKey]
		if !exists {
			b = &salesSeriesBucket{PeriodKey: bKey, PeriodLabel: bLabel}
			bucketsMap[bKey] = b
		}
		b.TotalOrders++

		isCompleted := isCompletedRevenueOrderStatus(status)
		isCancelled := status == "cancelled"
		isFailed := status == "delivery_failed"

		if isCancelled {
			cancelledOrders++
			cancelledAmountKurus += amtKurus
			b.CancelledOrders++
			if strings.TrimSpace(o.CouponCode) != "" {
				ca := couponAgg[o.CouponCode]
				if ca == nil {
					ca = &struct {
						Redeemed  int
						Cancelled int
						DiscKurus int64
					}{}
					couponAgg[o.CouponCode] = ca
				}
				ca.Cancelled++
			}
		} else if isFailed {
			failedOrders++
		} else if isCompleted {
			completedOrders++
			completedAmountKurus += amtKurus
			b.CompletedOrders++
			b.CompletedOrderAmount = fromKurus(toKurusNonNegative(b.CompletedOrderAmount) + amtKurus)
		} else {
			openOrders++
			openAmountKurus += amtKurus
			b.OpenOrderAmount = fromKurus(toKurusNonNegative(b.OpenOrderAmount) + amtKurus)
		}

		// Product, Category, Campaign & Coupon metrics exclude cancelled & failed orders
		if !isCancelled && !isFailed {
			totalCampDiscKurus += toKurusNonNegative(o.CampaignDiscount)
			totalCouponDiscKurus += toKurusNonNegative(o.CouponDiscount)

			seenProdInOrder := make(map[string]bool)
			for _, it := range o.Items {
				if it.Quantity <= 0 {
					continue
				}
				pid := it.ProductID.Hex()
				lineKurus := resolveItemLineKurus(it)

				pa := prodAgg[pid]
				if pa == nil {
					pa = &struct {
						Name       string
						Qty        int
						Orders     int
						SalesKurus int64
					}{Name: it.Name}
					prodAgg[pid] = pa
				}
				if pa.Name == "" && it.Name != "" {
					pa.Name = it.Name
				}
				pa.Qty += it.Quantity
				pa.SalesKurus += lineKurus
				if !seenProdInOrder[pid] {
					pa.Orders++
					seenProdInOrder[pid] = true
				}

				cats := prodCategories[pid]
				if len(cats) == 0 {
					cats = []string{"Diğer"}
				}
				for _, catName := range cats {
					cTrim := strings.TrimSpace(catName)
					if cTrim == "" {
						cTrim = "Diğer"
					}
					cat := catAgg[cTrim]
					if cat == nil {
						cat = &struct {
							Qty        int
							SalesKurus int64
						}{}
						catAgg[cTrim] = cat
					}
					cat.Qty += it.Quantity
					cat.SalesKurus += lineKurus
				}
			}

			for _, ac := range o.AppliedCampaigns {
				cm := campAgg[ac.CampaignID]
				if cm == nil {
					cm = &struct {
						Name      string
						Type      string
						Orders    int
						DiscKurus int64
					}{Name: ac.Name, Type: ac.Type}
					campAgg[ac.CampaignID] = cm
				}
				cm.Orders++
				cm.DiscKurus += toKurusNonNegative(ac.DiscountAmount)
			}

			if code := strings.TrimSpace(o.CouponCode); code != "" {
				ca := couponAgg[code]
				if ca == nil {
					ca = &struct {
						Redeemed  int
						Cancelled int
						DiscKurus int64
					}{}
					couponAgg[code] = ca
				}
				ca.Redeemed++
				ca.DiscKurus += toKurusNonNegative(o.CouponDiscount)
			}
		}

		// Courier performance
		if o.CourierID != nil && !o.CourierID.IsZero() {
			cid := o.CourierID.Hex()
			cName := strings.TrimSpace(o.CourierName)
			if cName == "" {
				cName = courierNames[cid]
			}
			if cName == "" {
				cName = cid
			}
			cp := courierAgg[cid]
			if cp == nil {
				cp = &struct {
					Name            string
					Delivered       int
					Failed          int
					Active          int
					DurationSeconds float64
					DurationSamples int
				}{Name: cName}
				courierAgg[cid] = cp
			}
			if isCompleted {
				cp.Delivered++
				if o.AssignedAt != nil && o.DeliveredAt != nil && o.DeliveredAt.After(*o.AssignedAt) {
					cp.DurationSeconds += o.DeliveredAt.Sub(*o.AssignedAt).Seconds()
					cp.DurationSamples++
				}
			} else if isFailed {
				cp.Failed++
			} else if !isCancelled {
				cp.Active++
			}
		}
	}

	series := make([]salesSeriesBucket, 0, len(bucketsMap))
	for _, b := range bucketsMap {
		series = append(series, *b)
	}
	sort.Slice(series, func(i, j int) bool {
		return series[i].PeriodKey < series[j].PeriodKey
	})

	topProducts := make([]topProductMetric, 0, len(prodAgg))
	for pid, pa := range prodAgg {
		topProducts = append(topProducts, topProductMetric{
			ProductID:   pid,
			Name:        pa.Name,
			Quantity:    pa.Qty,
			OrderCount:  pa.Orders,
			SalesAmount: fromKurus(pa.SalesKurus),
		})
	}
	sort.Slice(topProducts, func(i, j int) bool {
		if topProducts[i].Quantity != topProducts[j].Quantity {
			return topProducts[i].Quantity > topProducts[j].Quantity
		}
		return topProducts[i].SalesAmount > topProducts[j].SalesAmount
	})
	if len(topProducts) > 20 {
		topProducts = topProducts[:20]
	}

	categorySales := make([]categorySalesMetric, 0, len(catAgg))
	for catName, ca := range catAgg {
		categorySales = append(categorySales, categorySalesMetric{
			Category:    catName,
			Quantity:    ca.Qty,
			SalesAmount: fromKurus(ca.SalesKurus),
		})
	}
	sort.Slice(categorySales, func(i, j int) bool {
		return categorySales[i].SalesAmount > categorySales[j].SalesAmount
	})

	campPerf := make([]campaignPerfMetric, 0, len(campAgg))
	for cid, cm := range campAgg {
		campPerf = append(campPerf, campaignPerfMetric{
			CampaignID:          cid,
			Name:                cm.Name,
			Type:                cm.Type,
			OrdersApplied:       cm.Orders,
			TotalDiscountAmount: fromKurus(cm.DiscKurus),
		})
	}
	sort.Slice(campPerf, func(i, j int) bool {
		return campPerf[i].OrdersApplied > campPerf[j].OrdersApplied
	})

	couponPerf := make([]couponPerfMetric, 0, len(couponAgg))
	for code, ca := range couponAgg {
		couponPerf = append(couponPerf, couponPerfMetric{
			Code:                code,
			OrdersRedeemed:      ca.Redeemed,
			OrdersCancelled:     ca.Cancelled,
			TotalDiscountAmount: fromKurus(ca.DiscKurus),
		})
	}
	sort.Slice(couponPerf, func(i, j int) bool {
		return couponPerf[i].OrdersRedeemed > couponPerf[j].OrdersRedeemed
	})

	courierPerf := make([]courierPerfMetric, 0, len(courierAgg))
	for cid, cp := range courierAgg {
		avgMin := 0.0
		if cp.DurationSamples > 0 {
			avgMin = float64(int((cp.DurationSeconds/float64(cp.DurationSamples))/60.0*10)) / 10.0
		}
		courierPerf = append(courierPerf, courierPerfMetric{
			CourierID:          cid,
			CourierName:        cp.Name,
			DeliveredCount:     cp.Delivered,
			FailedCount:        cp.Failed,
			ActiveCount:        cp.Active,
			AvgDeliveryMinutes: avgMin,
		})
	}
	sort.Slice(courierPerf, func(i, j int) bool {
		return courierPerf[i].DeliveredCount > courierPerf[j].DeliveredCount
	})

	avgCompletedBasket := 0.0
	if completedOrders > 0 {
		avgCompletedBasket = fromKurus(completedAmountKurus / int64(completedOrders))
	}

	return salesReportPayload{
		From:                   from.Format(time.RFC3339),
		To:                     to.Format(time.RFC3339),
		Granularity:            gran,
		AccountingNote:         "Kapıda nakit/POS ödeme modelinde tahsilat mutabakat kaydı tutulmadığı için tutarlar 'Tamamlanan (Teslim Edilen) Sipariş Tutarı' olarak gösterilir; iptal edilen ve başarısız teslimatlar tamamlanan ciroya dahil edilmez.",
		ProfitabilityAvailable: false,
		ProfitabilityNote:      "Ürün alış maliyeti verileri katalogda bulunmadığından sahte kârlılık veya marj raporu oluşturulmamıştır.",
		Summary: gin.H{
			"totalOrders":           totalOrders,
			"completedOrders":       completedOrders,
			"openOrders":            openOrders,
			"cancelledOrders":       cancelledOrders,
			"failedOrders":          failedOrders,
			"completedOrderAmount":  fromKurus(completedAmountKurus),
			"openOrderAmount":       fromKurus(openAmountKurus),
			"cancelledOrderAmount":  fromKurus(cancelledAmountKurus),
			"averageBasketAmount":   avgCompletedBasket,
			"totalCampaignDiscount": fromKurus(totalCampDiscKurus),
			"totalCouponDiscount":   fromKurus(totalCouponDiscKurus),
		},
		Series:              series,
		TopProducts:         topProducts,
		CategorySales:       categorySales,
		CampaignPerformance: campPerf,
		CouponPerformance:   couponPerf,
		CourierPerformance:  courierPerf,
	}, nil
}

// AdminGetSalesReport returns structured sales analytics from real database records.
// GET /admin/api/reports/sales
func AdminGetSalesReport(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		const route = "GET /admin/api/reports/sales"
		defer handlePanic(c, route)

		if err := ensureDBConnection(c.Request.Context(), db); err != nil {
			respondWithError(c, http.StatusServiceUnavailable, route, "database unavailable")
			return
		}

		from, to, err := parseReportDateRange(c.Query("from"), c.Query("to"))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
		defer cancel()

		report, err := buildSalesReport(ctx, db, from, to, c.Query("granularity"))
		if err != nil {
			respondWithError(c, http.StatusInternalServerError, route, "db error")
			return
		}

		c.JSON(http.StatusOK, report)
	}
}

func sanitizeCSVCell(val string) string {
	trimmed := strings.TrimSpace(val)
	if trimmed == "" {
		return ""
	}
	switch trimmed[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + trimmed
	}
	return trimmed
}

// AdminExportSalesCSV exports the filtered sales report as a UTF-8 BOM CSV file.
// GET /admin/api/reports/sales/export.csv
func AdminExportSalesCSV(db *mongo.Database) gin.HandlerFunc {
	return func(c *gin.Context) {
		const route = "GET /admin/api/reports/sales/export.csv"
		defer handlePanic(c, route)

		from, to, err := parseReportDateRange(c.Query("from"), c.Query("to"))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
		defer cancel()

		report, err := buildSalesReport(ctx, db, from, to, c.Query("granularity"))
		if err != nil {
			respondWithError(c, http.StatusInternalServerError, route, "db error")
			return
		}

		var buf bytes.Buffer
		// UTF-8 BOM for Excel Turkish character rendering
		buf.Write([]byte{0xEF, 0xBB, 0xBF})

		w := csv.NewWriter(&buf)
		_ = w.Write([]string{"Bolum", "Anahtar", "Etiket", "Adet_Siparis", "Tutar_TL", "Ek_Bilgi"})

		// Period series
		for _, s := range report.Series {
			_ = w.Write([]string{
				"Donem_Satis",
				sanitizeCSVCell(s.PeriodKey),
				sanitizeCSVCell(s.PeriodLabel),
				strconv.Itoa(s.CompletedOrders),
				fmt.Sprintf("%.2f", s.CompletedOrderAmount),
				fmt.Sprintf("Toplam:%d Iptal:%d Acik:%.2f", s.TotalOrders, s.CancelledOrders, s.OpenOrderAmount),
			})
		}

		// Top products
		for _, p := range report.TopProducts {
			_ = w.Write([]string{
				"Cok_Satan_Urun",
				sanitizeCSVCell(p.ProductID),
				sanitizeCSVCell(p.Name),
				strconv.Itoa(p.Quantity),
				fmt.Sprintf("%.2f", p.SalesAmount),
				fmt.Sprintf("Siparis:%d", p.OrderCount),
			})
		}

		// Category sales
		for _, cat := range report.CategorySales {
			_ = w.Write([]string{
				"Kategori_Satis",
				sanitizeCSVCell(cat.Category),
				sanitizeCSVCell(cat.Category),
				strconv.Itoa(cat.Quantity),
				fmt.Sprintf("%.2f", cat.SalesAmount),
				"",
			})
		}

		// Coupons
		for _, cp := range report.CouponPerformance {
			_ = w.Write([]string{
				"Kupon_Performans",
				sanitizeCSVCell(cp.Code),
				sanitizeCSVCell(cp.Code),
				strconv.Itoa(cp.OrdersRedeemed),
				fmt.Sprintf("%.2f", cp.TotalDiscountAmount),
				fmt.Sprintf("Iptal:%d", cp.OrdersCancelled),
			})
		}

		// Couriers
		for _, cr := range report.CourierPerformance {
			_ = w.Write([]string{
				"Kurye_Performans",
				sanitizeCSVCell(cr.CourierID),
				sanitizeCSVCell(cr.CourierName),
				strconv.Itoa(cr.DeliveredCount),
				"0.00",
				fmt.Sprintf("Basarisiz:%d OrtDk:%.1f", cr.FailedCount, cr.AvgDeliveryMinutes),
			})
		}

		w.Flush()
		filename := fmt.Sprintf("herevemarket-rapor-%s.csv", time.Now().Format("20060102-1504"))
		c.Header("Content-Type", "text/csv; charset=utf-8")
		c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
		c.Data(http.StatusOK, "text/csv; charset=utf-8", buf.Bytes())
	}
}

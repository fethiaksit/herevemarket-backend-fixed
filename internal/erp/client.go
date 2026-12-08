// Package erp is the only HereveMarket integration boundary for the central catalog.
// It does not open PostgreSQL or replace the MongoDB identity/customer store.
package erp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	ErrUnavailable = errors.New("central ERP unavailable")
	ErrNotFound    = errors.New("central product not found")
	ErrInvalidData = errors.New("invalid central ERP response")
	decimalPattern = regexp.MustCompile(`^[0-9]+(?:\.[0-9]{1,2})?$`)
)

type Config struct {
	BaseURL, Token string
	AllowLocalHTTP bool
	Timeout        time.Duration
}
type Client struct {
	base  *url.URL
	token string
	http  *http.Client
}

func NewClient(cfg Config) (*Client, error) {
	u, err := url.Parse(cfg.BaseURL)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return nil, errors.New("ERP_BASE_URL must be an origin without credentials, query or path")
	}
	ip := net.ParseIP(u.Hostname())
	local := u.Hostname() == "localhost" || (ip != nil && ip.IsLoopback())
	if u.Scheme != "https" && !(u.Scheme == "http" && cfg.AllowLocalHTTP && local) {
		return nil, errors.New("ERP requires HTTPS (local HTTP requires explicit opt-in)")
	}
	if len(cfg.Token) < 32 {
		return nil, errors.New("ERP_SERVICE_TOKEN must be at least 32 characters")
	}
	timeout := cfg.Timeout
	if timeout == 0 {
		timeout = 5 * time.Second
	}
	if timeout < 0 || timeout > 30*time.Second {
		return nil, errors.New("invalid ERP timeout")
	}
	u.Path = ""
	return &Client{base: u, token: cfg.Token, http: &http.Client{Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

type Product struct {
	ID             string      `json:"id"`
	Name           string      `json:"name"`
	Barcode        string      `json:"barcode"`
	Brand          string      `json:"brand"`
	Category       []string    `json:"category"`
	Description    string      `json:"description"`
	ImagePath      string      `json:"imagePath"`
	ImageURL       string      `json:"imageUrl"`
	Price          json.Number `json:"price"`
	SalePrice      json.Number `json:"salePrice"`
	EffectivePrice json.Number `json:"effectivePrice"`
	SaleEnabled    bool        `json:"saleEnabled"`
	IsOnSale       bool        `json:"isOnSale"`
	Stock          json.Number `json:"stock"`
	InStock        bool        `json:"inStock"`
	IsActive       bool        `json:"isActive"`
	IsCampaign     bool        `json:"isCampaign"`
}
type Pagination struct {
	Page       int   `json:"page"`
	Limit      int   `json:"limit"`
	Total      int64 `json:"total"`
	TotalPages int64 `json:"totalPages"`
}
type ProductPage struct {
	Data       []Product  `json:"data"`
	Pagination Pagination `json:"pagination"`
}
type Category struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	IsActive bool   `json:"isActive"`
}
type storeProduct struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Barcode        string `json:"barcode"`
	Category       string `json:"category"`
	Brand          string `json:"brand"`
	Description    string `json:"description"`
	ImageURL       string `json:"image_url"`
	SalePrice      string `json:"sale_price"`
	Price          string `json:"price"`
	Stock          string `json:"stock"`
	IsActive       bool   `json:"is_active"`
	IsOnlineActive bool   `json:"is_online_active"`
	IsCampaign     bool   `json:"is_campaign"`
}

func decimalValue(s string) (*big.Rat, error) {
	if len(s) > 32 || !decimalPattern.MatchString(s) {
		return nil, ErrInvalidData
	}
	value, ok := new(big.Rat).SetString(s)
	if !ok || value.Sign() < 0 {
		return nil, ErrInvalidData
	}
	return value, nil
}
func validProductID(id string) bool {
	n, err := strconv.ParseUint(id, 10, 64)
	return err == nil && n > 0 && strconv.FormatUint(n, 10) == id
}
func (c *Client) adapt(raw storeProduct) (Product, error) {
	base, err := decimalValue(raw.SalePrice)
	if err != nil {
		return Product{}, err
	}
	price, err := decimalValue(raw.Price)
	if err != nil {
		return Product{}, err
	}
	stock, err := decimalValue(raw.Stock)
	if err != nil {
		return Product{}, err
	}
	max := big.NewRat(999999999999, 100)
	if !validProductID(raw.ID) || strings.TrimSpace(raw.Name) == "" || !raw.IsActive || !raw.IsOnlineActive || price.Sign() <= 0 || base.Sign() <= 0 || price.Cmp(max) > 0 || base.Cmp(max) > 0 || price.Cmp(base) > 0 || (raw.IsCampaign && price.Cmp(base) >= 0) || (!raw.IsCampaign && price.Cmp(base) != 0) {
		return Product{}, ErrInvalidData
	}
	imageURL := ""
	if raw.ImageURL != "" {
		image, err := url.Parse(raw.ImageURL)
		if err == nil {
			if image.IsAbs() && (image.Scheme == "https" || image.Scheme == "http") && image.User == nil {
				imageURL = image.String()
			} else if strings.HasPrefix(raw.ImageURL, "/") && !strings.HasPrefix(raw.ImageURL, "//") {
				imageURL = c.base.ResolveReference(image).String()
			}
		}
	}
	categories := []string{}
	if raw.Category != "" {
		categories = append(categories, raw.Category)
	}
	return Product{ID: raw.ID, Name: raw.Name, Barcode: raw.Barcode, Brand: raw.Brand, Category: categories, Description: raw.Description,
		ImagePath: imageURL, ImageURL: imageURL, Price: json.Number(raw.SalePrice), SalePrice: json.Number(raw.Price), EffectivePrice: json.Number(raw.Price),
		SaleEnabled: raw.IsCampaign, IsOnSale: raw.IsCampaign, Stock: json.Number(raw.Stock), InStock: stock.Sign() > 0, IsActive: true, IsCampaign: raw.IsCampaign}, nil
}

func (c *Client) request(ctx context.Context, method, path string, query url.Values, body io.Reader, result interface{}) error {
	return c.requestWithHeaders(ctx, method, path, query, body, nil, result)
}

func (c *Client) requestWithHeaders(ctx context.Context, method, path string, query url.Values, body io.Reader, headers map[string]string, result interface{}) error {
	target := *c.base
	target.Path = path
	target.RawQuery = query.Encode()
	req, err := http.NewRequestWithContext(ctx, method, target.String(), body)
	if err != nil {
		return ErrUnavailable
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http.Do(req)
	if err != nil {
		return ErrUnavailable
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return ErrNotFound
	}
	if res.StatusCode == 400 || res.StatusCode == 409 || res.StatusCode == 429 {
		var rejected struct {
			Code string `json:"code"`
		}
		_ = json.NewDecoder(io.LimitReader(res.Body, 2048)).Decode(&rejected)
		allowed := map[string]bool{"INSUFFICIENT_STOCK": true, "IDEMPOTENCY_CONFLICT": true, "PRICE_CHANGED": true, "INVALID_ORDER": true, "INVALID_TRANSITION": true, "RATE_LIMIT": true}
		if !allowed[rejected.Code] {
			rejected.Code = "INVALID_REQUEST"
		}
		return &APIError{Status: res.StatusCode, Code: rejected.Code}
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return fmt.Errorf("%w (HTTP %d)", ErrUnavailable, res.StatusCode)
	}
	if result == nil {
		return nil
	}
	decoder := json.NewDecoder(io.LimitReader(res.Body, 4<<20))
	decoder.UseNumber()
	if err = decoder.Decode(result); err != nil {
		return ErrInvalidData
	}
	var trailing interface{}
	if decoder.Decode(&trailing) != io.EOF {
		return ErrInvalidData
	}
	return nil
}
func (c *Client) Products(ctx context.Context, query url.Values, campaigns bool) (ProductPage, error) {
	path := "/api/store/products"
	if campaigns {
		path = "/api/store/campaigns"
	}
	var raw struct {
		Data       []storeProduct `json:"data"`
		Pagination Pagination     `json:"pagination"`
	}
	if err := c.request(ctx, http.MethodGet, path, query, nil, &raw); err != nil {
		return ProductPage{}, err
	}
	p := raw.Pagination
	if raw.Data == nil || p.Page < 1 || p.Limit < 1 || p.Limit > 100 || p.Total < 0 || p.TotalPages != (p.Total+int64(p.Limit)-1)/int64(p.Limit) || len(raw.Data) > p.Limit {
		return ProductPage{}, ErrInvalidData
	}
	products := make([]Product, 0, len(raw.Data))
	for _, r := range raw.Data {
		product, err := c.adapt(r)
		if err != nil {
			return ProductPage{}, err
		}
		if campaigns && !product.IsCampaign {
			return ProductPage{}, ErrInvalidData
		}
		products = append(products, product)
	}
	return ProductPage{Data: products, Pagination: p}, nil
}
func (c *Client) Product(ctx context.Context, id string) (Product, error) {
	if !validProductID(id) {
		return Product{}, ErrNotFound
	}
	var raw storeProduct
	if err := c.request(ctx, http.MethodGet, "/api/store/products/"+id, nil, nil, &raw); err != nil {
		return Product{}, err
	}
	if raw.ID != id {
		return Product{}, ErrInvalidData
	}
	return c.adapt(raw)
}
func (c *Client) ProductByBarcode(ctx context.Context, barcode string) (Product, error) {
	if barcode == "" || len(barcode) > 200 || strings.ContainsAny(barcode, "/?#\\") {
		return Product{}, ErrNotFound
	}
	var raw storeProduct
	if err := c.request(ctx, http.MethodGet, "/api/store/products/barcode/"+barcode, nil, nil, &raw); err != nil {
		return Product{}, err
	}
	if raw.Barcode != barcode {
		return Product{}, ErrInvalidData
	}
	return c.adapt(raw)
}
func (c *Client) Categories(ctx context.Context) ([]Category, error) {
	var categories []Category
	if err := c.request(ctx, http.MethodGet, "/api/store/categories", nil, nil, &categories); err != nil {
		return nil, err
	}
	if categories == nil {
		return nil, ErrInvalidData
	}
	for _, cat := range categories {
		if cat.ID == "" || strings.TrimSpace(cat.Name) == "" || !cat.IsActive {
			return nil, ErrInvalidData
		}
	}
	return categories, nil
}

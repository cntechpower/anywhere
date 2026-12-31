package handler

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-contrib/cors"
	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/gin-gonic/gin"

	"github.com/cntechpower/anywhere/dao"
	"github.com/cntechpower/anywhere/internal/log"
	"github.com/cntechpower/anywhere/internal/metrics"
	"github.com/cntechpower/anywhere/server/conf"
	"github.com/cntechpower/anywhere/util"
)

var (
	RespUserPassIsRequired = gin.H{
		"code": http.StatusBadRequest,
		"data": "用户名和密码不能为空",
	}
	RespUserPassWrong = gin.H{
		"code": http.StatusUnauthorized,
		"data": "用户名或密码错误",
	}

	RespUserLoginSuccess = gin.H{
		"code": http.StatusOK,
		"data": "登陆成功",
	}
)

const (
	sessionMaxAge = 7 * 24 * 3600
	shutdownGrace = 5 * time.Second
)

// addUIRouter serves the built SPA from dir and falls back to index.html for
// client side routes. The previous implementation depended on the unmaintained
// gin-gonic/contrib/static package.
func addUIRouter(router *gin.Engine, dir string) error {
	if !util.CheckPathExist(dir) {
		return fmt.Errorf("static dir %q not found", dir)
	}
	fileServer := http.FileServer(http.Dir(dir))
	indexFile := filepath.Join(dir, "index.html")

	router.NoRoute(func(c *gin.Context) {
		requestPath := c.Request.URL.Path
		if strings.HasPrefix(requestPath, "/api/") {
			c.JSON(http.StatusNotFound, gin.H{"code": http.StatusNotFound, "data": "api not found"})
			return
		}
		cleanPath := filepath.Clean("/" + requestPath)
		target := filepath.Join(dir, cleanPath)
		if info, err := os.Stat(target); err == nil && !info.IsDir() {
			if strings.HasPrefix(cleanPath, "/assets/") {
				// Vite emits content hashed file names, so they can be cached
				// forever.
				c.Header("Cache-Control", "public, max-age=31536000, immutable")
			}
			fileServer.ServeHTTP(c.Writer, c.Request)
			return
		}
		if filepath.Ext(cleanPath) != "" {
			c.Status(http.StatusNotFound)
			return
		}
		c.File(indexFile)
	})
	return nil
}

func (a *API) addAPIRouter(router *gin.Engine, restHandler http.Handler) {
	apiRouter := router.Group("/api")
	apiRouter.Any("/*any", func(c *gin.Context) {
		switch {
		case c.Request.Method == http.MethodGet && c.Request.URL.Path == "/api/v1/whoami":
			a.WhoAmI(c)
			return
		case c.Request.Method == http.MethodGet && c.Request.URL.Path == "/api/v1/system/info":
			a.SystemInfoJSON(c)
			return
		case c.Request.Method == http.MethodGet && c.Request.URL.Path == "/api/v1/agent/list":
			a.ListAgentJSON(c)
			return
		case c.Request.Method == http.MethodGet && c.Request.URL.Path == "/api/v1/audit/list":
			a.ListAuditJSON(c)
			return
		case c.Request.Method == http.MethodGet && c.Request.URL.Path == "/api/v1/proxy/list":
			a.ListProxyJSON(c)
			return
		case c.Request.Method == http.MethodGet && c.Request.URL.Path == "/api/v1/proxy/port/check":
			a.CheckPortJSON(c)
			return
		case c.Request.Method == http.MethodPost && c.Request.URL.Path == "/api/v1/proxy/toggle":
			a.ToggleProxyJSON(c)
			return
		case c.Request.Method == http.MethodPost && c.Request.URL.Path == "/api/v1/proxy/remark":
			a.UpdateProxyRemarkJSON(c)
			return
		case c.Request.Method == http.MethodPost && c.Request.URL.Path == "/api/v1/proxy/p2p":
			a.SetProxyPreferP2PJSON(c)
			return
		case c.Request.Method == http.MethodPost && c.Request.URL.Path == "/api/v1/proxy/p2p/dial":
			a.DialProxyP2PJSON(c)
			return
		case c.Request.Method == http.MethodPost && c.Request.URL.Path == "/api/v1/proxy/compress":
			a.SetProxyCompressJSON(c)
			return
		case c.Request.Method == http.MethodPost && c.Request.URL.Path == "/api/v1/proxy/ratelimit":
			a.SetProxyBandwidthLimitJSON(c)
			return
		case c.Request.Method == http.MethodPost && c.Request.URL.Path == "/api/v1/proxy/listenip":
			a.SetProxyListenIPJSON(c)
			return
		case c.Request.Method == http.MethodPost && c.Request.URL.Path == "/api/v1/proxy/probe":
			a.ProbeProxyJSON(c)
			return
		case c.Request.Method == http.MethodPost && c.Request.URL.Path == "/api/v1/proxy/whitelist/temp":
			a.GrantTempWhitelistJSON(c)
			return
		}
		restHandler.ServeHTTP(c.Writer, c.Request)
	})
}

// securityHeaders sets a few defensive headers on every response.
func securityHeaders(c *gin.Context) {
	h := c.Writer.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "same-origin")
	c.Next()
}

// csrfProtect rejects state changing requests whose Origin/Referer points to a
// different host. Combined with SameSite=Lax cookies this closes CSRF on the
// cookie authenticated API.
func csrfProtect(c *gin.Context) {
	switch c.Request.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		c.Next()
		return
	}
	origin := c.GetHeader("Origin")
	if origin == "" {
		origin = c.GetHeader("Referer")
	}
	if origin != "" {
		parsed, err := url.Parse(origin)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
				"code": http.StatusForbidden,
				"data": "invalid origin header",
			})
			return
		}
		if parsed.Host != c.Request.Host {
			// The Vite dev server runs on another port (same site, different
			// origin) while CORS is enabled, so allow it explicitly.
			if cfg := conf.Current(); cfg != nil && cfg.UiConfig != nil && cfg.UiConfig.DebugMode && (parsed.Host == "localhost:3000" || parsed.Host == "127.0.0.1:3000") {
				c.Next()
				return
			}
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
				"code": http.StatusForbidden,
				"data": "cross origin request rejected",
			})
			return
		}
	}
	c.Next()
}

func (a *API) StartUIAndAPIService(ctx context.Context, restHandler http.Handler, errChan chan error) {
	cfg := conf.Current()
	if !cfg.UiConfig.IsWebEnable {
		return
	}
	if err := util.CheckAddrValid(cfg.UiConfig.WebAddr); err != nil {
		errChan <- err
		return
	}
	// Set the gin mode before gin.New() so the startup banner is not printed in
	// release mode.
	if cfg.UiConfig.DebugMode {
		gin.SetMode(gin.DebugMode)
	} else {
		gin.SetMode(gin.ReleaseMode)
	}
	router := gin.New()
	_ = router.SetTrustedProxies(nil)

	router.Use(tracingAndAccessLogMiddleware())
	router.Use(metrics.GinMiddleware())
	router.Use(securityHeaders)
	router.Use(csrfProtect)
	router.Use(gin.Recovery())

	if cfg.UiConfig.DebugMode {
		router.Use(cors.New(cors.Config{
			AllowOrigins:     []string{"http://localhost:3000", "http://127.0.0.1:3000"},
			AllowMethods:     []string{"GET", "POST", "PUT", "DELETE", "OPTIONS"},
			AllowHeaders:     []string{"Origin", "Content-Type", "Accept", "Authorization", "traceparent"},
			AllowCredentials: true,
			MaxAge:           12 * time.Hour,
		}))
	}

	store := cookie.NewStore(conf.SessionKey())
	store.Options(sessions.Options{
		Path:     "/",
		MaxAge:   sessionMaxAge,
		HttpOnly: true,
		Secure:   cfg.UiConfig.EnableTLS,
		SameSite: http.SameSiteLaxMode,
	})
	router.Use(sessions.Sessions("anywhere", store))

	if cfg.UiConfig.SkipLogin {
		log.Warnf(log.NewHeader("http"), "ui_config.skip_login is enabled, the management API is NOT authenticated. "+
			"Never enable this on a public server.")
	} else {
		router.Use(a.SessionFilter)
	}

	router.GET("/healthz", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})
	router.GET("/readyz", func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
		defer cancel()
		if a.server == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"status": "not_ready", "reason": "server uninitialized"})
			return
		}
		if err := dao.Ping(ctx); err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"status": "not_ready", "reason": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"status": "ready"})
	})
	router.GET("/metrics", gin.WrapH(metrics.Handler()))
	router.POST("/user_login", a.UserLogin)
	router.POST("/user_logout", a.UserLogout)
	staticDir := a.staticDir
	if staticDir == "" {
		staticDir = "./static"
	}
	if err := addUIRouter(router, staticDir); err != nil {
		// API-only deployments are valid; the UI just stays unavailable.
		log.Warnf(log.NewHeader("http"), "%v, the web UI is disabled. Run `make ui` to build it.", err)
	}
	a.addAPIRouter(router, restHandler)

	srv := &http.Server{
		Addr:              cfg.UiConfig.WebAddr,
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownGrace)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()

	if cfg.UiConfig.EnableTLS {
		if cfg.HttpSSL == nil {
			errChan <- fmt.Errorf("ui_config.enable_tls is true but http_ssl_config is missing")
			return
		}
		errChan <- srv.ListenAndServeTLS(cfg.HttpSSL.CertFile, cfg.HttpSSL.KeyFile)
	} else {
		errChan <- srv.ListenAndServe()
	}
}

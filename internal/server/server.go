package server

import (
	"log"
	"net/http"
	"net/url"
	"time"

	"gopanel/internal/handler"
	"gopanel/internal/util"
	"gopanel/web"
)

// Start serves the panel and its API on addr until the listener fails.
func Start(addr string, development bool) error {
	handler.Development = development

	srv := &http.Server{
		Addr:              addr,
		Handler:           Routes(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	log.Printf("GoPanel is listening on http://%s", addr)
	return srv.ListenAndServe()
}

// Routes builds the complete handler: public pages, setup endpoints, and the
// API, which requires a session.
func Routes() http.Handler {
	api := http.NewServeMux()
	api.HandleFunc("/api/load", util.LoadHandler)
	api.HandleFunc("/api/disk-usage", util.DiskUsageHandler)
	api.HandleFunc("/api/resource-usage", util.ResourceUtilHandler)
	api.HandleFunc("/api/list-sites", util.ListSites)
	api.HandleFunc("/api/write-siteconf", util.WriteSiteConf)
	api.HandleFunc("/api/php-versions", util.ListPHPVersions)
	api.HandleFunc("/api/list-redirects", util.ListRedirects)
	api.HandleFunc("/api/write-redirects", util.WriteRedirects)
	api.HandleFunc("/api/list-crons", util.ListCronJobs)
	api.HandleFunc("/api/write-crons", util.WriteCronJobs)
	api.HandleFunc("/api/list-services", util.ListServices)
	api.HandleFunc("/api/restart-service", util.RestartService)
	api.HandleFunc("/api/list-logs", util.ListLogs)
	api.HandleFunc("/api/read-log", util.ReadLog)
	api.HandleFunc("/api/list-files", util.ListFiles)
	api.HandleFunc("/api/upload-file", util.UploadFile)
	api.HandleFunc("/api/rename-file", util.RenameFile)
	api.HandleFunc("/api/copy-file", util.CopyFile)
	api.HandleFunc("/api/download-file", util.DownloadFile)
	api.HandleFunc("/api/delete-file", util.DeleteFile)
	api.HandleFunc("/api/compress-file", util.CompressFile)
	api.HandleFunc("/api/extract-file", util.ExtractFile)
	api.HandleFunc("/api/get-file", util.GetFile)
	api.HandleFunc("/api/update-file", util.UpdateFile)
	api.HandleFunc("/api/fix-permissions", util.FixPermissions)

	mux := http.NewServeMux()
	mux.HandleFunc("/", handler.FrontendHandler)
	mux.Handle("/static/", web.Static())
	mux.Handle("/api/", requireAuth(api))
	mux.HandleFunc("/validate-otp", handler.ValidateOTPHandler)
	mux.HandleFunc("/logout", handler.LogoutHandler)

	// Needed before an account exists; each guards itself once setup is done.
	mux.HandleFunc("/api/status", handler.StatusHandler)
	mux.HandleFunc("/api/install-stack", handler.StackInstallationHandler)
	mux.HandleFunc("/api/generate-2fa.png", handler.Generate2FAHandler)

	return logRequests(sameOrigin(mux))
}

func requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !handler.Authenticated(r) {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// sameOrigin rejects state-changing requests sent by another site's pages.
// Browsers always attach Origin to those; non-browser clients may omit it.
func sameOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if origin := r.Header.Get("Origin"); origin != "" {
				u, err := url.Parse(origin)
				if err != nil || u.Host != r.Host {
					http.Error(w, "Cross-origin request rejected", http.StatusForbidden)
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		log.Println(r.Method, r.URL.Path, r.RemoteAddr)
		next.ServeHTTP(w, r)
	})
}

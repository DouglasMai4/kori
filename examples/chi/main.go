// Kori on a Chi router. This example is its own module, so Kori itself does
// not depend on Chi.
package main

import (
	"log"
	"net/http"

	"github.com/douglasmai4/kori"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

func main() {
	log.Println("listening on :8080")
	log.Fatal(http.ListenAndServe(":8080", newRouter()))
}

func newRouter() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.Logger, middleware.Recoverer)

	r.NotFound(func(w http.ResponseWriter, r *http.Request) {
		kori.HandleError(w, r, kori.NotFound("not found"))
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		kori.HandleError(w, r, kori.NewError(http.StatusMethodNotAllowed, "method not allowed"))
	})

	r.Get("/health", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("ok"))
	})

	api := kori.Group(r, "/api")
	kori.GET(api, "/users/{id:[0-9]+}", getUser)

	r.Route("/admin", func(r chi.Router) {
		r.Use(middleware.NoCache)
		kori.GET(r, "/users/{id}", getUser)
	})

	return r
}

func getUser(w http.ResponseWriter, r *http.Request) error {
	var p struct {
		ID int `path:"id" validate:"min=1"`
	}
	if err := kori.BindPath(r, &p); err != nil {
		return err
	}
	return kori.JSON(w, http.StatusOK, map[string]int{"id": p.ID})
}

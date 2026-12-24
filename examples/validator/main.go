// This example replaces Kori's validator with go-playground/validator, for
// projects that need rules Kori does not have.
package main

import (
	"errors"
	"log"
	"net/http"
	"reflect"
	"strings"

	"github.com/douglasmai4/kori"
	"github.com/go-playground/validator/v10"
)

func newValidator() func(v any) error {
	validate := validator.New(validator.WithRequiredStructEnabled())
	validate.RegisterTagNameFunc(func(f reflect.StructField) string {
		for _, tag := range []string{"json", "query", "path", "header", "form"} {
			if name, _, _ := strings.Cut(f.Tag.Get(tag), ","); name != "" && name != "-" {
				return name
			}
		}
		return f.Name
	})

	return func(v any) error {
		err := validate.Struct(v)
		fields, ok := errors.AsType[validator.ValidationErrors](err)
		if !ok {
			return err
		}

		details := make([]kori.ValidationDetail, len(fields))
		for i, f := range fields {
			details[i] = kori.ValidationDetail{
				Field:   f.Field(),
				Tag:     f.Tag(),
				Param:   f.Param(),
				Message: f.Error(),
			}
		}
		return kori.UnprocessableEntity("validation failed", details)
	}
}

type payment struct {
	Card string `json:"card" validate:"required,credit_card"`
}

func createPayment(w http.ResponseWriter, r *http.Request) error {
	var input payment
	if err := kori.BindJSON(r, &input); err != nil {
		return err
	}
	return kori.NoContent(w)
}

func main() {
	kori.SetValidator(newValidator())

	mux := http.NewServeMux()
	kori.POST(mux, "/payments", createPayment)

	log.Println("listening on :8080")
	log.Fatal(http.ListenAndServe(":8080", mux))
}

package httpapi

import (
	_ "embed"
	"encoding/json"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

//go:embed api_messages.json
var apiMessagesJSON []byte

var apiMessages = func() map[string]map[string]string {
	var messages map[string]map[string]string
	if err := json.Unmarshal(apiMessagesJSON, &messages); err != nil {
		panic(err)
	}
	return messages
}()

// preferredLanguage honors the client's order when quality weights are equal.
func preferredLanguage(header string) string {
	best, quality := "en", 0.0
	for entry := range strings.SplitSeq(header, ",") {
		tag, parameters, _ := strings.Cut(entry, ";")
		tag = strings.ToLower(strings.TrimSpace(tag))
		weight := 1.0
		for parameter := range strings.SplitSeq(parameters, ";") {
			key, value, _ := strings.Cut(parameter, "=")
			if strings.EqualFold(strings.TrimSpace(key), "q") {
				number, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
				if err != nil || math.IsNaN(number) || number < 0 || number > 1 {
					weight = 0
				} else {
					weight = number
				}
				break
			}
		}
		if weight <= quality {
			continue
		}
		language, subtags, _ := strings.Cut(tag, "-")
		if language == "zh" {
			language = "zh-Hans"
			for subtag := range strings.SplitSeq(subtags, "-") {
				if subtag == "hant" || subtag == "tw" || subtag == "hk" || subtag == "mo" {
					language = "zh-Hant"
				}
				if len(subtag) == 4 {
					break
				}
			}
		}
		if apiMessages[language] != nil {
			best, quality = language, weight
		}
	}
	return best
}

type localizedResponse struct {
	http.ResponseWriter
	language string
}

func (w *localizedResponse) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func baseResponseWriter(w http.ResponseWriter) http.ResponseWriter {
	if response, ok := w.(*localizedResponse); ok {
		return response.Unwrap()
	}
	return w
}

func withLanguage(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		language := preferredLanguage(strings.Join(r.Header.Values("Accept-Language"), ","))
		next.ServeHTTP(&localizedResponse{ResponseWriter: w, language: language}, r)
	})
}

func localizedMessage(w http.ResponseWriter, message string) string {
	if !slices.Contains(w.Header().Values("Vary"), "Accept-Language") {
		w.Header().Add("Vary", "Accept-Language")
	}
	if response, ok := w.(*localizedResponse); ok {
		if translated, ok := apiMessages[response.language][message]; ok {
			w.Header().Set("Content-Language", response.language)
			return translated
		}
		if _, known := apiMessages["zh-Hans"][message]; known {
			w.Header().Set("Content-Language", "en")
		}
	}
	return message
}

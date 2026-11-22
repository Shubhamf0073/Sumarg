// Package maps is the server's one Google Maps Platform call: Routes API computeRoutes, made when a route's stops
// change (docs/02 A12, invariant 9). It knows nothing about schools: points in, path + per-leg durations out.
package maps

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/config"
)

// Endpoint is Routes API v2 computeRoutes.
const Endpoint = "https://routes.googleapis.com/directions/v2:computeRoutes"

// Timeout bounds one call. It runs inside a request, so it must stay well under httpx.RequestTimeout.
const Timeout = 8 * time.Second

// MaxIntermediates is the Routes API limit on waypoints between origin and destination.
const MaxIntermediates = 25

// fieldMask asks only for what is stored: fewer fields, smaller response (and the SKU doesn't grow).
const fieldMask = "routes.distanceMeters,routes.polyline.encodedPolyline,routes.legs.duration"

// maxResponse caps the body read; a 25-stop route's encoded polyline is tens of KB.
const maxResponse = 2 << 20

// Point is a WGS84 position.
type Point struct{ Lat, Lon float64 }

// Path is a driving route through the points, in order.
type Path struct {
	Polyline  string          // Google encoded polyline
	DistanceM int32           // whole route
	Legs      []time.Duration // len(points)-1: leg i is points[i] → points[i+1]
}

// Router computes a driving path through two or more points. Tests use a fake; nil means "not configured".
type Router interface {
	Route(ctx context.Context, points []Point) (Path, error)
}

// ErrNoRoute is returned when Google finds no drivable route between the points.
var ErrNoRoute = errors.New("maps: no route between the points")

// Client calls the Routes API with the server key (restricted to the VPS IP, docs/15).
type Client struct {
	Key      config.Secret
	HTTP     *http.Client
	Endpoint string // Endpoint unless a test points it elsewhere
}

// NewClient returns a Routes client, or nil when key is empty (APP_ENV=local without maps: routes save without a path).
func NewClient(key config.Secret) *Client {
	if key.Reveal() == "" {
		return nil
	}
	// No redirects: Go would forward X-Goog-Api-Key to a same-domain redirect target.
	noRedirect := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Client{Key: key, HTTP: &http.Client{Timeout: Timeout, CheckRedirect: noRedirect}, Endpoint: Endpoint}
}

type latLng struct {
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}

type waypoint struct {
	Location struct {
		LatLng latLng `json:"latLng"`
	} `json:"location"`
}

type request struct {
	Origin            waypoint   `json:"origin"`
	Destination       waypoint   `json:"destination"`
	Intermediates     []waypoint `json:"intermediates,omitempty"`
	TravelMode        string     `json:"travelMode"`
	RoutingPreference string     `json:"routingPreference"`
	PolylineEncoding  string     `json:"polylineEncoding"`
}

type response struct {
	Routes []struct {
		DistanceMeters int32 `json:"distanceMeters"`
		Polyline       struct {
			EncodedPolyline string `json:"encodedPolyline"`
		} `json:"polyline"`
		Legs []struct {
			Duration string `json:"duration"` // protobuf Duration, "123s"
		} `json:"legs"`
	} `json:"routes"`
}

func wp(p Point) waypoint {
	var w waypoint
	w.Location.LatLng = latLng{Latitude: p.Lat, Longitude: p.Lon}
	return w
}

// Route makes one computeRoutes call: points[0] → points[1..n-2] as stopovers → points[n-1]. Traffic-unaware, so the
// planned offsets are a typical drive (learned offsets take over after 3 trips, docs/05 §5). Errors never carry the
// key or the response body.
func (c *Client) Route(ctx context.Context, points []Point) (Path, error) {
	if len(points) < 2 || len(points)-2 > MaxIntermediates {
		return Path{}, fmt.Errorf("maps: %d points (want 2–%d)", len(points), MaxIntermediates+2)
	}
	req := request{Origin: wp(points[0]), Destination: wp(points[len(points)-1]), TravelMode: "DRIVE",
		RoutingPreference: "TRAFFIC_UNAWARE", PolylineEncoding: "ENCODED_POLYLINE"}
	for _, p := range points[1 : len(points)-1] {
		req.Intermediates = append(req.Intermediates, wp(p))
	}
	body, err := json.Marshal(req)
	if err != nil {
		return Path{}, fmt.Errorf("maps: encode: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Endpoint, bytes.NewReader(body))
	if err != nil {
		return Path{}, fmt.Errorf("maps: request: %w", err)
	}
	hr.Header.Set("Content-Type", "application/json")
	hr.Header.Set("X-Goog-Api-Key", c.Key.Reveal())
	hr.Header.Set("X-Goog-FieldMask", fieldMask)
	res, err := c.HTTP.Do(hr)
	if err != nil {
		return Path{}, fmt.Errorf("maps: call: %w", err) // *url.Error names the URL; the key is in a header
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, maxResponse))
		return Path{}, fmt.Errorf("maps: routes api status %d", res.StatusCode)
	}
	var out response
	if err := json.NewDecoder(io.LimitReader(res.Body, maxResponse)).Decode(&out); err != nil {
		return Path{}, fmt.Errorf("maps: decode: %w", err)
	}
	return parse(out, len(points))
}

func parse(out response, points int) (Path, error) {
	if len(out.Routes) == 0 || out.Routes[0].Polyline.EncodedPolyline == "" {
		return Path{}, ErrNoRoute
	}
	r := out.Routes[0]
	if len(r.Legs) != points-1 {
		return Path{}, fmt.Errorf("maps: %d legs for %d points", len(r.Legs), points)
	}
	p := Path{Polyline: r.Polyline.EncodedPolyline, DistanceM: r.DistanceMeters, Legs: make([]time.Duration, len(r.Legs))}
	for i, l := range r.Legs {
		d := time.Duration(0)
		if l.Duration != "" { // a zero-length leg (two stops at one place) may leave it out
			var err error
			if d, err = time.ParseDuration(l.Duration); err != nil || d < 0 {
				return Path{}, fmt.Errorf("maps: leg %d duration %q", i, l.Duration)
			}
		}
		p.Legs[i] = d
	}
	return p, nil
}

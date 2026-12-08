package maps

import "errors"

// ErrBadPolyline: the string is not a Google encoded polyline (truncated or out of range).
var ErrBadPolyline = errors.New("maps: bad encoded polyline")

// maxPolylinePoints bounds a decode (a route's path is a few thousand points at most).
const maxPolylinePoints = 100_000

// DecodePolyline decodes a Google encoded polyline (precision 5), the format Routes API returns.
func DecodePolyline(s string) ([]Point, error) {
	var out []Point
	var lat, lon int64
	for i := 0; i < len(s); {
		if len(out) >= maxPolylinePoints {
			return nil, ErrBadPolyline
		}
		dlat, n, err := polyValue(s, i)
		if err != nil {
			return nil, err
		}
		i = n
		dlon, n, err := polyValue(s, i)
		if err != nil {
			return nil, err
		}
		i = n
		lat += dlat
		lon += dlon
		p := Point{Lat: float64(lat) / 1e5, Lon: float64(lon) / 1e5}
		if p.Lat < -90 || p.Lat > 90 || p.Lon < -180 || p.Lon > 180 {
			return nil, ErrBadPolyline
		}
		out = append(out, p)
	}
	return out, nil
}

// polyValue reads one zig-zag varint (5-bit chunks offset by 63) starting at i; it returns the value and the next
// index.
func polyValue(s string, i int) (int64, int, error) {
	var result int64
	for shift := uint(0); ; shift += 5 {
		if i >= len(s) || shift > 30 {
			return 0, 0, ErrBadPolyline
		}
		b := int64(s[i]) - 63
		i++
		if b < 0 || b > 63 {
			return 0, 0, ErrBadPolyline
		}
		result |= (b & 0x1f) << shift
		if b < 0x20 {
			break
		}
	}
	if result&1 != 0 {
		return ^(result >> 1), i, nil
	}
	return result >> 1, i, nil
}

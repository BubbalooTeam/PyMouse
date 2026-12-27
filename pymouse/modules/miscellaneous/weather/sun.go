package weather

import (
	"math"
	"time"
)

// SkyState describes where the sun is for a given place and instant. It is
// used by the weather card so that the sun (or moon) sits at a position that
// matches the local time, and so the sky gradient follows the real light.
type SkyState struct {
	// Altitude is the sun elevation above the horizon in degrees
	// (negative = below the horizon).
	Altitude float64
	// Azimuth is degrees clockwise from true north (east=90, west=270).
	Azimuth float64
	// IsDay is true between sunrise and sunset.
	IsDay bool
	// Frac is the progress through the current period: during the day it goes
	// 0 (sunrise) -> 1 (sunset); during the night 0 (sunset) -> 1 (sunrise).
	Frac     float64
	Sunrise  time.Time
	Sunset   time.Time
	Now      time.Time
	Fallback bool // true when no coordinates were available
}

func rad(d float64) float64 { return d * math.Pi / 180 }
func deg(r float64) float64 { return r * 180 / math.Pi }

// solarParams returns the sun declination (radians) and the equation of time
// (minutes) for a UTC instant, using the NOAA solar calculator equations.
func solarParams(t time.Time) (decl float64, eqTime float64) {
	jd := float64(t.UnixNano())/1e9/86400.0 + 2440587.5
	T := (jd - 2451545.0) / 36525.0

	l0 := math.Mod(280.46646+T*(36000.76983+T*0.0003032), 360)
	m := 357.52911 + T*(35999.05029-0.0001537*T)
	e := 0.016708634 - T*(0.000042037+0.0000001267*T)

	c := math.Sin(rad(m))*(1.914602-T*(0.004817+0.000014*T)) +
		math.Sin(rad(2*m))*(0.019993-0.000101*T) +
		math.Sin(rad(3*m))*0.000289
	trueLong := l0 + c
	omega := 125.04 - 1934.136*T
	appLong := trueLong - 0.00569 - 0.00478*math.Sin(rad(omega))

	meanObliq := 23 + (26+(21.448-T*(46.815+T*(0.00059-T*0.001813)))/60)/60
	obliq := meanObliq + 0.00256*math.Cos(rad(omega))

	decl = math.Asin(math.Sin(rad(obliq)) * math.Sin(rad(appLong)))

	y := math.Tan(rad(obliq/2)) * math.Tan(rad(obliq/2))
	eqTime = 4 * deg(y*math.Sin(2*rad(l0))-
		2*e*math.Sin(rad(m))+
		4*e*y*math.Sin(rad(m))*math.Cos(2*rad(l0))-
		0.5*y*y*math.Sin(4*rad(l0))-
		1.25*e*e*math.Sin(2*rad(m)))
	return decl, eqTime
}

// sunAltitude returns the sun elevation (degrees) at lat/lon (east positive).
func sunAltitude(lat, lon float64, t time.Time) float64 {
	t = t.UTC()
	decl, eq := solarParams(t)
	minutes := float64(t.Hour()*60+t.Minute()) + float64(t.Second())/60
	tst := math.Mod(minutes+eq+4*lon, 1440)
	if tst < 0 {
		tst += 1440
	}
	ha := tst/4 - 180
	cosZ := math.Sin(rad(lat))*math.Sin(decl) + math.Cos(rad(lat))*math.Cos(decl)*math.Cos(rad(ha))
	cosZ = math.Max(-1, math.Min(1, cosZ))
	return 90 - deg(math.Acos(cosZ))
}

// sunAzimuth returns degrees clockwise from true north: east is 90 and west
// is 270. The card projects this direction onto its horizontal street view.
func sunAzimuth(lat, lon float64, t time.Time) float64 {
	t = t.UTC()
	decl, eq := solarParams(t)
	minutes := float64(t.Hour()*60+t.Minute()) + float64(t.Second())/60
	tst := math.Mod(minutes+eq+4*lon, 1440)
	if tst < 0 {
		tst += 1440
	}
	ha := rad(tst/4 - 180)
	az := deg(math.Atan2(math.Sin(ha), math.Cos(ha)*math.Sin(rad(lat))-math.Tan(decl)*math.Cos(rad(lat)))) + 180
	return math.Mod(az+360, 360)
}

// ComputeSky returns the sky state for a place at the given instant. The
// timezone is only used to decide which civil day sunrise/sunset belong to.
func ComputeSky(lat, lon float64, loc *time.Location, now time.Time) SkyState {
	if loc == nil {
		loc = time.UTC
	}
	local := now.In(loc)

	// No usable coordinates: fall back to a simple 06:00-18:00 day.
	if lat == 0 && lon == 0 {
		return fallbackSky(local)
	}

	// Sunrise/sunset for the local civil date, evaluated at local noon.
	noon := time.Date(local.Year(), local.Month(), local.Day(), 12, 0, 0, 0, loc)
	decl, eq := solarParams(noon.UTC())
	cosHA := (math.Cos(rad(90.833)) / (math.Cos(rad(lat)) * math.Cos(decl))) -
		math.Tan(rad(lat))*math.Tan(decl)

	base := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC)
	var sunrise, sunset time.Time
	switch {
	case cosHA > 1: // polar night
		sunrise = base.Add(12 * time.Hour)
		sunset = sunrise
	case cosHA < -1: // midnight sun
		sunrise = base
		sunset = base.Add(24 * time.Hour)
	default:
		ha := deg(math.Acos(cosHA))
		riseMin := 720 - 4*(lon+ha) - eq
		setMin := 720 - 4*(lon-ha) - eq
		sunrise = base.Add(time.Duration(riseMin * float64(time.Minute)))
		sunset = base.Add(time.Duration(setMin * float64(time.Minute)))
	}

	alt := sunAltitude(lat, lon, now)
	st := SkyState{Altitude: alt, Azimuth: sunAzimuth(lat, lon, now), Sunrise: sunrise.In(loc), Sunset: sunset.In(loc), Now: local}
	st.IsDay = alt > -0.833

	if st.IsDay {
		span := sunset.Sub(sunrise).Seconds()
		if span > 0 {
			st.Frac = clamp01(now.Sub(sunrise).Seconds() / span)
		} else {
			st.Frac = 0.5
		}
		return st
	}

	var prevSet, nextRise time.Time
	if now.Before(sunrise) {
		prevSet, nextRise = sunset.Add(-24*time.Hour), sunrise
	} else {
		prevSet, nextRise = sunset, sunrise.Add(24*time.Hour)
	}
	if span := nextRise.Sub(prevSet).Seconds(); span > 0 {
		st.Frac = clamp01(now.Sub(prevSet).Seconds() / span)
	} else {
		st.Frac = 0.5
	}
	return st
}

func fallbackSky(local time.Time) SkyState {
	h := float64(local.Hour()) + float64(local.Minute())/60
	st := SkyState{Fallback: true, Now: local}
	day := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, local.Location())
	st.Sunrise = day.Add(6 * time.Hour)
	st.Sunset = day.Add(18 * time.Hour)
	if h >= 6 && h <= 18 {
		st.IsDay = true
		st.Frac = (h - 6) / 12
		st.Altitude = 70*math.Sin(math.Pi*st.Frac) - 0.8
		st.Azimuth = math.Mod(90-180*st.Frac+360, 360) // passa pelo norte
		return st
	}
	if h > 18 {
		st.Frac = (h - 18) / 12
	} else {
		st.Frac = (h + 6) / 12
	}
	st.Altitude = -20
	st.Azimuth = 270 - 180*st.Frac
	return st
}

func clamp01(v float64) float64 {
	return math.Max(0, math.Min(1, v))
}

// celestialPosition maps the progress through the day (0..1) to the centre of
// the sun/moon on the 600x250 card. It was calibrated against the design: at
// ~87.5% of the day the sun sits at (434.5, 54.5) and just after sunrise it is
// near (81, 65), low on the left, exactly like the reference mockups.
func celestialPosition(frac float64) (x, y float64) {
	frac = clamp01(frac)
	x = 60 + 428*frac
	y = 100 - 60*math.Pow(math.Sin(math.Pi*frac), 0.29)
	return x, y
}

// sunAlpha is how opaque the sun is: faint near the horizon (golden hour),
// fully opaque once it is high in the sky.
func sunAlpha(altitude float64) float64 {
	s := clamp01((altitude + 0.833) / 20)
	return 0.30 + 0.70*math.Pow(s, 1.4)
}

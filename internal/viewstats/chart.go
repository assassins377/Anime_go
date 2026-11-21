package viewstats

import (
	"fmt"
	"strconv"
)

// Chart — геометрия серверного SVG (координаты в viewBox, без style=).
type Chart struct {
	ViewBox   string
	Bars      []ChartBar
	YTicks    []ChartTick
	XTicks    []ChartTick
	BaselineY string
}

// ChartBar — столбец одного дня.
type ChartBar struct {
	X, Y, W, H string
	Label      string // дата, для title/aria
	Value      string
}

// ChartTick — подпись оси.
type ChartTick struct {
	X, Y  string
	Label string
}

const (
	chartW    = 640.0
	chartH    = 220.0
	chartPadL = 48.0
	chartPadR = 12.0
	chartPadT = 16.0
	chartPadB = 36.0
)

// Layout строит столбчатый график по ряду. Пустой ряд даёт только оси.
func Layout(s Series) Chart {
	c := Chart{ViewBox: fmt.Sprintf("0 0 %g %g", chartW, chartH)}
	plotW := chartW - chartPadL - chartPadR
	plotH := chartH - chartPadT - chartPadB
	base := chartPadT + plotH
	c.BaselineY = fmtNum(base)

	maxV := int64(0)
	for _, p := range s.Points {
		if p.Views > maxV {
			maxV = p.Views
		}
	}
	if maxV < 1 {
		maxV = 1
	}

	// Подписи Y: 0, середина, максимум (целые, без дублей при max=1).
	yt := uniqueInt64([]int64{0, maxV / 2, maxV})
	for _, v := range yt {
		y := base - (float64(v)/float64(maxV))*plotH
		c.YTicks = append(c.YTicks, ChartTick{X: fmtNum(chartPadL - 8), Y: fmtNum(y + 4), Label: strconv.FormatInt(v, 10)})
	}

	n := len(s.Points)
	if n == 0 {
		return c
	}
	gap := plotW / float64(n)
	barW := gap * 0.7
	if barW < 1 {
		barW = 1
	}
	// подписи X: все 7 дней; иначе первая, шаг и последняя.
	labelEvery := 1
	if n > 7 && n <= 30 {
		labelEvery = 5
	} else if n > 30 {
		labelEvery = 15
	}
	for i, p := range s.Points {
		x := chartPadL + gap*float64(i) + (gap-barW)/2
		h := (float64(p.Views) / float64(maxV)) * plotH
		y := base - h
		c.Bars = append(c.Bars, ChartBar{
			X: fmtNum(x), Y: fmtNum(y), W: fmtNum(barW), H: fmtNum(h),
			Label: p.Day.Format("2006-01-02"), Value: strconv.FormatInt(p.Views, 10),
		})
		if i == 0 || i == n-1 || i%labelEvery == 0 {
			c.XTicks = append(c.XTicks, ChartTick{
				X: fmtNum(x + barW/2), Y: fmtNum(base + 16),
				Label: p.Day.Format("02.01"),
			})
		}
	}
	return c
}

func fmtNum(v float64) string {
	return strconv.FormatFloat(v, 'f', 2, 64)
}

func uniqueInt64(in []int64) []int64 {
	seen := map[int64]bool{}
	var out []int64
	for _, v := range in {
		if seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

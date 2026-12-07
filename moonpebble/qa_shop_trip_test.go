package main

import (
	"testing"
	"time"
)

// The whole evening of Dec 5 as the phone recorded it (fixes a few minutes apart): home, a drive to the shop, five
// minutes at the shop, a drive back, home. The shop must show up as a stop, and both drives must be driving.
func TestShopTripShowsTheStopAndBothDrives(t *testing.T) {
	raw := [][5]float64{
		{1796511491, 35.02011, -80.83661, 11, 0},
		{1796511737, 35.02012, -80.83663, 10, 0},
		{1796512023, 35.02014, -80.83659, 11, 0},
		{1796512267, 35.02011, -80.83658, 11, 0},
		{1796512368, 35.01991, -80.83545, 42, 0},
		{1796512616, 35.02010, -80.83663, 11, 0},
		{1796512895, 35.02011, -80.83660, 11, 0},
		{1796512903, 35.02012, -80.83665, 9, 0},
		{1796512910, 35.02015, -80.83667, 7, 0},
		{1796513013, 35.02012, -80.83678, 24, 0},
		{1796513203, 35.02012, -80.83661, 11, 0},
		{1796513278, 35.02011, -80.83662, 11, 0},
		{1796513318, 35.02011, -80.83661, 11, 0},
		{1796513561, 35.02007, -80.83680, 17, 0},
		{1796513608, 35.02127, -80.83764, 13, 0},
		{1796513802, 35.02366, -80.84358, 3, 14},
		{1796514034, 35.02416, -80.84809, 17, 0},
		{1796514337, 35.02366, -80.84790, 49, 0},
		{1796514480, 35.02038, -80.83702, 32, 0},
		{1796514493, 35.02014, -80.83675, 4, 0},
		{1796514500, 35.02009, -80.83678, 11, 0},
		{1796514742, 35.02013, -80.83659, 11, 0},
		{1796514984, 35.02012, -80.83663, 15, 0},
		{1796515227, 35.02010, -80.83660, 11, 0},
		{1796515264, 35.02011, -80.83661, 11, 0},
		{1796515273, 35.02013, -80.83661, 5, 0},
		{1796515295, 35.02012, -80.83658, 4, 0},
		{1796515385, 35.02004, -80.83646, 10, 0},
		{1796515637, 35.02006, -80.83650, 100, 0},
	}
	var pts []Point
	for _, r := range raw {
		acc, v := r[3], r[4]
		pts = append(pts, Point{TS: int64(r[0]), Lat: r[1], Lon: r[2], Acc: &acc, Speed: &v})
	}
	est := time.FixedZone("EST", -5*3600)
	day := time.Date(2026, 12, 5, 0, 0, 0, 0, est).Unix()
	sum := BuildDay(pts, nil, day, day+86400, day+86400, defaultTimeline, nil)
	var stays, drives int
	for _, e := range sum.Entries {
		t.Logf("%s %s-%s mode=%s dist=%.0f", e.Kind, time.Unix(e.Start, 0).In(est).Format("15:04:05"), time.Unix(e.End, 0).In(est).Format("15:04:05"), e.Mode, e.DistanceM)
		if e.Kind == "stay" {
			stays++
		}
		if e.Kind == "move" {
			if e.Mode != "driving" {
				t.Errorf("move %d-%d is %s, not driving", e.Start, e.End, e.Mode)
			}
			drives++
		}
	}
	if stays != 3 || drives != 2 {
		t.Errorf("want home, shop, home with two drives; got %d stays and %d moves", stays, drives)
	}
}

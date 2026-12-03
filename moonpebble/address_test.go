package main

import "testing"

func TestAddressFull(t *testing.T) {
	cases := []struct {
		a    *Address
		want string
	}{
		{&Address{Housenumber: "17235", Street: "Westmill Lane", City: "Charlotte", State: "North Carolina", Postcode: "28277", CountryCode: "us"},
			"17235 Westmill Lane, Charlotte, North Carolina 28277"},
		{&Address{Housenumber: "12", Street: "Torstraße", City: "Berlin", Postcode: "10119", Country: "Germany", CountryCode: "de"},
			"Torstraße 12, 10119 Berlin, Germany"},
		{&Address{Name: "Hyde Park", City: "London", Country: "United Kingdom", CountryCode: "gb"}, "Hyde Park, London, United Kingdom"},
		{nil, ""},
	}
	for _, c := range cases {
		if got := c.a.Full(); got != c.want {
			t.Errorf("Full() = %q, want %q", got, c.want)
		}
	}
}

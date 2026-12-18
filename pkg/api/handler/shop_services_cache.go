package handler

import "time"

// shopServices holds each shop's public service list for a short time. The
// customer shop page and the booking page read it on every visit and it changes
// only when the seller edits a service, so many visitors cost one read.
//
// Only a list that has services in it is kept. A made-up shop id returns an
// empty list, and caching those would let anyone fill the cache.
//
// A save by the seller clears the shop's entry (invalidateShopServices), so the
// next visitor sees it at once on that server. With more than one server the
// others catch up when the 30 seconds end.
var shopServices = newShortCache(30 * time.Second)

func invalidateShopServices(shopID string) { shopServices.drop(shopID) }

package shegergebeta

import (
	"encoding/json"
	"fmt"
	"html"
	"strconv"
	"strings"

	"hubel/server/internal/ingest"
)

// detailQuery reads one place with every related row the public site shows.
const detailQuery = `query Place($id: bigint!) {
  placesByPk(id: $id) {
    id
    name
    type
    status
    description
    contactEmail
    contactPhoneNumber
    contactAltPhoneNumber
    orderPhoneNumber1
    orderPhoneNumber2
    contactWebsite
    offerTakeouts
    youtubeVideoUrl
    youtubeVideoSummaryUrl
    view_count
    category { title }
    placeType { value description }
    light_logo { url }
    featured_medias { url }
    placeLocations {
      title
      isMainLocation
      location
      area { name address }
      city { name }
    }
    placeAmbiances { ambiance { title } }
    placeAmenities {
      description
      isTag
      amenity { title description }
    }
    placeTags { tag { title } }
    placeSocialMedias {
      url
      socialMedia { name url }
    }
    open_hours { day from to reason }
    placeMedias {
      isFeatured
      isSummary
      isCard
      media { url }
    }
    place_aggregate_summary {
      avgDishPrice
      avgRating
      minDishPrice
      maxDishPrice
      sumLikes
      bmCount
    }
    placeReviewsAggregate { aggregate { count } }
    menus {
      id
      title
      description
      ingridients
      sides
      price
      timeToPrepare
      isFeatured
      isHouseSpecial
      type
      category { title }
    }
  }
}`

type detailResponse struct {
	Data struct {
		Place *detailPlace `json:"placesByPk"`
	} `json:"data"`
	Errors []graphQLError `json:"errors"`
}

type detailPlace struct {
	ID                     int64           `json:"id"`
	Name                   *string         `json:"name"`
	Type                   string          `json:"type"`
	Status                 string          `json:"status"`
	Description            *string         `json:"description"`
	ContactEmail           *string         `json:"contactEmail"`
	ContactPhoneNumber     *string         `json:"contactPhoneNumber"`
	ContactAltPhoneNumber  *string         `json:"contactAltPhoneNumber"`
	OrderPhoneNumber1      *string         `json:"orderPhoneNumber1"`
	OrderPhoneNumber2      *string         `json:"orderPhoneNumber2"`
	ContactWebsite         *string         `json:"contactWebsite"`
	OfferTakeouts          bool            `json:"offerTakeouts"`
	YoutubeVideoURL        *string         `json:"youtubeVideoUrl"`
	YoutubeVideoSummaryURL *string         `json:"youtubeVideoSummaryUrl"`
	ViewCount              *int            `json:"view_count"`
	Category               *titleRow       `json:"category"`
	PlaceType              *valueRow       `json:"placeType"`
	LightLogo              *mediaRow       `json:"light_logo"`
	FeaturedMedias         []mediaRow      `json:"featured_medias"`
	PlaceLocations         []locationRow   `json:"placeLocations"`
	PlaceAmbiances         []ambianceRow   `json:"placeAmbiances"`
	PlaceAmenities         []amenityRow    `json:"placeAmenities"`
	PlaceTags              []tagRow        `json:"placeTags"`
	PlaceSocialMedias      []socialRow     `json:"placeSocialMedias"`
	OpenHours              []openHourRow   `json:"open_hours"`
	PlaceMedias            []placeMediaRow `json:"placeMedias"`
	Aggregate              *aggregateRow   `json:"place_aggregate_summary"`
	Reviews                *reviewsRow     `json:"placeReviewsAggregate"`
	Menus                  []menuRow       `json:"menus"`
}

type menuRow struct {
	ID             int64     `json:"id"`
	Title          *string   `json:"title"`
	Description    *string   `json:"description"`
	Ingredients    *string   `json:"ingridients"`
	Sides          *string   `json:"sides"`
	Price          *float64  `json:"price"`
	TimeToPrepare  *int      `json:"timeToPrepare"`
	IsFeatured     bool      `json:"isFeatured"`
	IsHouseSpecial bool      `json:"isHouseSpecial"`
	Type           string    `json:"type"`
	Category       *titleRow `json:"category"`
}

type titleRow struct {
	Title *string `json:"title"`
}

type valueRow struct {
	Value       *string `json:"value"`
	Description *string `json:"description"`
}

type mediaRow struct {
	URL *string `json:"url"`
}

type locationRow struct {
	Title          *string   `json:"title"`
	IsMainLocation bool      `json:"isMainLocation"`
	Location       *geoPoint `json:"location"`
	Area           *areaRow  `json:"area"`
	City           *cityRow  `json:"city"`
}

type geoPoint struct {
	Coordinates []float64 `json:"coordinates"`
}

type areaRow struct {
	Name    *string `json:"name"`
	Address *string `json:"address"`
}

type cityRow struct {
	Name *string `json:"name"`
}

type ambianceRow struct {
	Ambiance *titleRow `json:"ambiance"`
}

type amenityRow struct {
	Description *string   `json:"description"`
	IsTag       bool      `json:"isTag"`
	Amenity     *titleRow `json:"amenity"`
}

type tagRow struct {
	Tag *titleRow `json:"tag"`
}

type socialRow struct {
	URL         *string    `json:"url"`
	SocialMedia *socialRef `json:"socialMedia"`
}

type socialRef struct {
	Name *string `json:"name"`
	URL  *string `json:"url"`
}

type openHourRow struct {
	Day    *string `json:"day"`
	From   *string `json:"from"`
	To     *string `json:"to"`
	Reason *string `json:"reason"`
}

type placeMediaRow struct {
	IsFeatured bool      `json:"isFeatured"`
	IsSummary  bool      `json:"isSummary"`
	IsCard     bool      `json:"isCard"`
	Media      *mediaRow `json:"media"`
}

type aggregateRow struct {
	AvgDishPrice *float64 `json:"avgDishPrice"`
	AvgRating    *float64 `json:"avgRating"`
	MinDishPrice *float64 `json:"minDishPrice"`
	MaxDishPrice *float64 `json:"maxDishPrice"`
	SumLikes     *int     `json:"sumLikes"`
	BmCount      *int     `json:"bmCount"`
}

type reviewsRow struct {
	Aggregate *struct {
		Count int `json:"count"`
	} `json:"aggregate"`
}

type socialEntry struct {
	Name string
	URL  string
}

type menuEntry struct {
	ID             int64
	Title          string
	Description    string
	Category       string
	Type           string
	Ingredients    string
	Sides          string
	Price          string
	TimeToPrepare  string
	IsFeatured     bool
	IsHouseSpecial bool
}

// detailValues is everything the record needs beyond the core fields. Keeping
// it separate makes the attribute, raw, and flag builders easy to test.
type detailValues struct {
	spec            placeType
	unmapped        bool
	logo            string
	geo             string
	amenities       []string
	tags            []string
	ambiances       []string
	socials         []socialEntry
	hours           string
	price           string
	rating          string
	ratingCount     string
	likes           string
	views           string
	photoURLs       []string
	listingCategory string
	businessType    string
	youtube         string
	takeout         bool
	menus           []menuEntry
}

// parseDetail reads one GraphQL place response into a publisher record.
func (a *Adapter) parseDetail(item ingest.WorkItem, body []byte) (ingest.Result, error) {
	var response detailResponse
	if err := json.Unmarshal(body, &response); err != nil {
		return ingest.Result{}, fmt.Errorf("shegergebeta: decode detail %q: %w: %w", item.URL, err, ingest.ErrPermanent)
	}
	if err := graphQLFailure(response.Errors); err != nil {
		return ingest.Result{}, fmt.Errorf("shegergebeta: detail %q: %w", item.Key, err)
	}
	if response.Data.Place == nil {
		// The row disappeared between discovery and detail. There is nothing to
		// publish and retrying cannot help.
		return ingest.Result{}, nil
	}
	place := response.Data.Place

	rec := &ingest.Record{
		SourceKey: item.Key,
		Kind:      recordKind,
		SourceURL: item.URL,
	}
	rec.Name = publishedText(deref(place.Name))
	rec.Descriptions.Long = publishedText(deref(place.Description))
	if rec.Descriptions.Long != "" {
		rec.Descriptions.LongHTML = "<p>" + html.EscapeString(rec.Descriptions.Long) + "</p>"
	}
	rec.Address = detailAddress(place)
	rec.Phones = detailPhones(place)
	rec.Emails = splitEmails(deref(place.ContactEmail))
	rec.Website = detailWebsite(place)

	spec, mapped := placeTypeFor(place.Type)
	if mapped {
		rec.Categories = []ingest.Category{a.categoryFor(spec)}
		populateCategories(rec)
	}

	values := detailValues{
		spec:            spec,
		unmapped:        !mapped,
		logo:            detailLogo(place),
		geo:             detailGeo(place),
		amenities:       detailAmenities(place),
		tags:            detailTags(place),
		ambiances:       detailAmbiances(place),
		socials:         detailSocials(place),
		hours:           detailHours(place),
		price:           detailPrice(place.Aggregate),
		rating:          detailRating(place.Aggregate),
		ratingCount:     detailRatingCount(place.Reviews),
		likes:           detailLikes(place.Aggregate),
		views:           detailViews(place.ViewCount),
		photoURLs:       detailPhotoURLs(place),
		listingCategory: detailListingCategory(place),
		businessType:    detailBusinessType(place),
		youtube:         detailYouTube(place),
		takeout:         place.OfferTakeouts,
		menus:           detailMenus(place),
	}

	rec.Attributes = buildAttributes(rec, values)
	flags := captureFlags(rec, values)
	// Capture flags are provenance attributes, not quality flags: the publisher
	// writes quality_flags only when it seeds a new row, so a flag kept there
	// would stay true after the gap is filled.
	rec.Attributes = appendAttribute(rec.Attributes, ingest.Attribute{
		Key:   "capture_flags",
		Label: "Capture flags",
		Value: strings.Join(flags, ", "),
	})
	rec.Raw = buildRaw(rec, place, values)

	return ingest.Result{Record: rec}, nil
}

func detailListingCategory(place *detailPlace) string {
	if place.Category == nil {
		return ""
	}
	return publishedText(deref(place.Category.Title))
}

func detailBusinessType(place *detailPlace) string {
	if place.PlaceType != nil {
		if value := publishedText(deref(place.PlaceType.Value)); value != "" {
			return value
		}
		if value := publishedText(deref(place.PlaceType.Description)); value != "" {
			return value
		}
	}
	return titleCase(place.Type)
}

// detailAddress prefers the location the place marks as main and falls back to
// the first published location.
func detailAddress(place *detailPlace) ingest.Address {
	location := mainLocation(place.PlaceLocations)
	if location == nil {
		return ingest.Address{}
	}
	address := ingest.Address{
		Street: publishedText(deref(location.Title)),
	}
	if location.City != nil {
		address.City = publishedText(deref(location.City.Name))
	}
	if location.Area != nil {
		address.Region = publishedText(deref(location.Area.Name))
		if address.City == "" {
			address.City = publishedText(deref(location.Area.Address))
		}
	}
	if strings.EqualFold(address.Street, address.City) {
		address.Street = ""
	}
	if address.Country == "" && (address.Street != "" || address.City != "") {
		address.Country = "Ethiopia"
	}
	return address
}

func mainLocation(rows []locationRow) *locationRow {
	for i := range rows {
		if rows[i].IsMainLocation {
			return &rows[i]
		}
	}
	if len(rows) > 0 {
		return &rows[0]
	}
	return nil
}

func detailPhones(place *detailPlace) []ingest.Phone {
	phone := func(raw, kind string) ingest.Phone {
		return ingest.Phone{Kind: kind, Number: publishedText(raw)}
	}
	phones := []ingest.Phone{
		phone(deref(place.ContactPhoneNumber), contactPhoneKind(deref(place.ContactPhoneNumber))),
		phone(deref(place.ContactAltPhoneNumber), contactPhoneKind(deref(place.ContactAltPhoneNumber))),
		phone(deref(place.OrderPhoneNumber1), "other"),
		phone(deref(place.OrderPhoneNumber2), "other"),
	}
	return normalizePhones(phones)
}

// contactPhoneKind treats Ethiopian mobile prefixes as mobile and everything
// else as an office line. The site stores numbers without the leading zero.
func contactPhoneKind(raw string) string {
	digits := strings.TrimLeft(strings.TrimSpace(raw), "+ ")
	digits = strings.TrimPrefix(digits, "251")
	digits = strings.TrimPrefix(digits, "0")
	switch {
	case strings.HasPrefix(digits, "9"), strings.HasPrefix(digits, "7"):
		return "mobile"
	default:
		return "office"
	}
}

func detailWebsite(place *detailPlace) string {
	if website := normalizeWebsite(deref(place.ContactWebsite)); website != "" {
		return website
	}
	for _, social := range detailSocials(place) {
		if strings.EqualFold(social.Name, "Website") {
			if website := normalizeWebsite(social.URL); website != "" {
				return website
			}
		}
	}
	return ""
}

func detailLogo(place *detailPlace) string {
	if place.LightLogo != nil {
		if logo := normalizeWebsite(deref(place.LightLogo.URL)); logo != "" {
			return logo
		}
	}
	for _, media := range place.FeaturedMedias {
		if logo := normalizeWebsite(deref(media.URL)); logo != "" {
			return logo
		}
	}
	for _, media := range place.PlaceMedias {
		if media.Media != nil {
			if logo := normalizeWebsite(deref(media.Media.URL)); logo != "" {
				return logo
			}
		}
	}
	return ""
}

func detailGeo(place *detailPlace) string {
	location := mainLocation(place.PlaceLocations)
	if location == nil || location.Location == nil || len(location.Location.Coordinates) < 2 {
		return ""
	}
	return formatFloat(location.Location.Coordinates[0]) + "," +
		formatFloat(location.Location.Coordinates[1])
}

func detailAmenities(place *detailPlace) []string {
	out := make([]string, 0, len(place.PlaceAmenities))
	for _, row := range place.PlaceAmenities {
		if row.Amenity == nil {
			continue
		}
		out = appendUnique(out, publishedText(deref(row.Amenity.Title)))
	}
	return out
}

func detailTags(place *detailPlace) []string {
	out := make([]string, 0, len(place.PlaceTags))
	for _, row := range place.PlaceTags {
		if row.Tag == nil {
			continue
		}
		out = appendUnique(out, publishedText(deref(row.Tag.Title)))
	}
	return out
}

func detailAmbiances(place *detailPlace) []string {
	out := make([]string, 0, len(place.PlaceAmbiances))
	for _, row := range place.PlaceAmbiances {
		if row.Ambiance == nil {
			continue
		}
		out = appendUnique(out, publishedText(deref(row.Ambiance.Title)))
	}
	return out
}

func detailSocials(place *detailPlace) []socialEntry {
	out := make([]socialEntry, 0, len(place.PlaceSocialMedias))
	for _, row := range place.PlaceSocialMedias {
		url := normalizeWebsite(deref(row.URL))
		if url == "" {
			continue
		}
		name := "Link"
		if row.SocialMedia != nil {
			if published := publishedText(deref(row.SocialMedia.Name)); published != "" {
				name = published
			}
		}
		out = append(out, socialEntry{Name: name, URL: url})
	}
	return out
}

func detailHours(place *detailPlace) string {
	rows := make([]string, 0, len(place.OpenHours))
	for _, row := range place.OpenHours {
		day := publishedText(deref(row.Day))
		from := publishedText(deref(row.From))
		to := publishedText(deref(row.To))
		switch {
		case day == "":
			continue
		case from != "" && to != "":
			rows = append(rows, day+": "+from+"-"+to)
		case from != "":
			rows = append(rows, day+": from "+from)
		case to != "":
			rows = append(rows, day+": until "+to)
		}
	}
	return strings.Join(rows, "; ")
}

func detailPrice(aggregate *aggregateRow) string {
	if aggregate == nil {
		return ""
	}
	minPrice := ""
	maxPrice := ""
	if aggregate.MinDishPrice != nil && *aggregate.MinDishPrice > 0 {
		minPrice = formatFloat(*aggregate.MinDishPrice)
	}
	if aggregate.MaxDishPrice != nil && *aggregate.MaxDishPrice > 0 {
		maxPrice = formatFloat(*aggregate.MaxDishPrice)
	}
	switch {
	case minPrice == "" && maxPrice == "":
		return ""
	case minPrice == "":
		return maxPrice + " ETB"
	case maxPrice == "" || minPrice == maxPrice:
		return minPrice + " ETB"
	default:
		return minPrice + " - " + maxPrice + " ETB"
	}
}

func detailRating(aggregate *aggregateRow) string {
	if aggregate == nil || aggregate.AvgRating == nil || *aggregate.AvgRating <= 0 {
		return ""
	}
	return strconv.FormatFloat(*aggregate.AvgRating, 'f', 1, 64)
}

func detailRatingCount(reviews *reviewsRow) string {
	if reviews == nil || reviews.Aggregate == nil {
		return ""
	}
	return strconv.Itoa(reviews.Aggregate.Count)
}

func detailLikes(aggregate *aggregateRow) string {
	if aggregate == nil || aggregate.SumLikes == nil {
		return ""
	}
	return strconv.Itoa(*aggregate.SumLikes)
}

func detailViews(views *int) string {
	if views == nil {
		return ""
	}
	return strconv.Itoa(*views)
}

func detailMenus(place *detailPlace) []menuEntry {
	out := make([]menuEntry, 0, len(place.Menus))
	for _, row := range place.Menus {
		category := ""
		if row.Category != nil {
			category = publishedText(deref(row.Category.Title))
		}
		price := ""
		if row.Price != nil {
			price = formatFloat(*row.Price)
		}
		timeToPrepare := ""
		if row.TimeToPrepare != nil && *row.TimeToPrepare > 0 {
			timeToPrepare = strconv.Itoa(*row.TimeToPrepare)
		}
		out = append(out, menuEntry{
			ID:             row.ID,
			Title:          publishedText(deref(row.Title)),
			Description:    publishedText(deref(row.Description)),
			Category:       category,
			Type:           row.Type,
			Ingredients:    publishedText(deref(row.Ingredients)),
			Sides:          publishedText(deref(row.Sides)),
			Price:          price,
			TimeToPrepare:  timeToPrepare,
			IsFeatured:     row.IsFeatured,
			IsHouseSpecial: row.IsHouseSpecial,
		})
	}
	return out
}

func detailPhotoURLs(place *detailPlace) []string {
	out := make([]string, 0, len(place.PlaceMedias))
	for _, row := range place.PlaceMedias {
		if row.Media == nil {
			continue
		}
		if url := normalizeWebsite(deref(row.Media.URL)); url != "" {
			out = appendUnique(out, url)
		}
	}
	return out
}

func detailYouTube(place *detailPlace) string {
	if url := normalizeWebsite(deref(place.YoutubeVideoURL)); url != "" {
		return url
	}
	return normalizeWebsite(deref(place.YoutubeVideoSummaryURL))
}

func buildAttributes(rec *ingest.Record, values detailValues) []ingest.Attribute {
	attrs := make([]ingest.Attribute, 0, 24)
	add := func(key, label, value string) {
		if strings.TrimSpace(value) == "" {
			return
		}
		attrs = appendAttribute(attrs, ingest.Attribute{Key: key, Label: label, Value: value})
	}

	add("business_name", "Business name", rec.Name)
	add("source_profile_id", "Source profile id", rec.SourceKey)
	add("business_type", "Business type", values.businessType)
	add("address", "Address", joinAddress(rec.Address))
	add("website", "Website", rec.Website)
	for _, phone := range rec.Phones {
		add("telephone", "Telephone", phone.Number)
	}
	for _, email := range rec.Emails {
		add("email", "Email", email)
	}
	add("description_long", "Description", rec.Descriptions.Long)
	if len(rec.Categories) > 0 {
		names := make([]string, 0, len(rec.Categories))
		for _, category := range rec.Categories {
			names = append(names, category.CategoryLabel)
		}
		add("categories", "Categories", strings.Join(names, ", "))
	}
	add("listing_category", "Listing category", values.listingCategory)
	add("amenities", "Amenities", strings.Join(values.amenities, ", "))
	add("tags", "Tags", strings.Join(values.tags, ", "))
	add("ambiances", "Ambiances", strings.Join(values.ambiances, ", "))
	add("social_media", "Social media", joinSocials(values.socials))
	add("opening_hours", "Opening hours", values.hours)
	add("price_range", "Price range", values.price)
	add("rating", "Rating", values.rating)
	add("rating_count", "Rating count", values.ratingCount)
	add("likes", "Likes", values.likes)
	add("view_count", "View count", values.views)
	add("takeout", "Takeout", boolText(values.takeout))
	add("youtube", "YouTube", values.youtube)
	add("geo", "Geo", values.geo)
	add("logo_url", "Logo", values.logo)
	add("photo_count", "Photo count", strconv.Itoa(len(values.photoURLs)))
	add("menu_count", "Menu count", strconv.Itoa(len(values.menus)))
	return attrs
}

func buildRaw(rec *ingest.Record, place *detailPlace, values detailValues) map[string]any {
	phones := make([]map[string]string, 0, len(rec.Phones))
	for _, phone := range rec.Phones {
		phones = append(phones, map[string]string{"kind": phone.Kind, "number": phone.Number})
	}
	categories := make([]map[string]string, 0, len(rec.Categories))
	for _, category := range rec.Categories {
		categories = append(categories, map[string]string{
			"sector":   category.SectorSlug,
			"category": category.CategorySlug,
			"label":    category.CategoryLabel,
		})
	}
	socials := make([]map[string]string, 0, len(values.socials))
	for _, social := range values.socials {
		socials = append(socials, map[string]string{"name": social.Name, "url": social.URL})
	}
	menus := make([]map[string]any, 0, len(values.menus))
	for _, menu := range values.menus {
		menus = append(menus, map[string]any{
			"id":               menu.ID,
			"title":            menu.Title,
			"description":      menu.Description,
			"category":         menu.Category,
			"type":             menu.Type,
			"ingredients":      menu.Ingredients,
			"sides":            menu.Sides,
			"price":            menu.Price,
			"time_to_prepare":  menu.TimeToPrepare,
			"is_featured":      menu.IsFeatured,
			"is_house_special": menu.IsHouseSpecial,
		})
	}
	return map[string]any{
		"name":             rec.Name,
		"type":             place.Type,
		"status":           place.Status,
		"address":          rec.Address,
		"phones":           phones,
		"emails":           rec.Emails,
		"website":          rec.Website,
		"description":      rec.Descriptions.Long,
		"categories":       categories,
		"listing_category": values.listingCategory,
		"business_type":    values.businessType,
		"amenities":        values.amenities,
		"tags":             values.tags,
		"ambiances":        values.ambiances,
		"social_medias":    socials,
		"opening_hours":    values.hours,
		"price_range":      values.price,
		"geo":              values.geo,
		"logo":             values.logo,
		"photo_urls":       values.photoURLs,
		"offer_takeouts":   place.OfferTakeouts,
		"youtube":          values.youtube,
		"menus":            menus,
	}
}

func captureFlags(rec *ingest.Record, values detailValues) []string {
	var flags []string
	if strings.TrimSpace(rec.Name) == "" {
		flags = append(flags, "invalid_name")
	}
	if rec.Descriptions.Long == "" {
		flags = append(flags, "missing_description")
	}
	if joinAddress(rec.Address) == "" {
		flags = append(flags, "missing_address")
	}
	if len(rec.Phones) == 0 && len(rec.Emails) == 0 && rec.Website == "" {
		flags = append(flags, "missing_contact")
	}
	if len(rec.Categories) == 0 {
		flags = append(flags, "no_categories")
	}
	if values.unmapped {
		flags = append(flags, "sector_unmapped")
	}
	if values.logo == "" {
		flags = append(flags, "missing_logo")
	}
	return flags
}

package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"math/rand"
	"os"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Business represents a business entity for seeding
type Business struct {
	ID                uuid.UUID
	TIN               string
	RegisteredName    string
	TradeName         *string
	BusinessType      string
	OperationalStatus string
	RegistrationDate  time.Time
	Address           string
	ContactPhone      *string
	ContactEmail      *string
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

// Business types for random generation
var businessTypes = []string{
	"sole_proprietorship",
	"partnership",
	"private_limited_company",
	"cooperative",
	"ngo",
	"government_entity",
}

// Operational statuses for random generation
var operationalStatuses = []string{
	"active",
	"inactive",
	"suspended",
	"closed",
}

// Common business names for random generation
var businessNames = []string{
	"Addis Ababa", "Sheba", "Ethio", "Afro", "Tana", "Awash", "Rift", "Simien", "Bale", "Omo",
	"Abyssinia", "Lalibela", "Gondar", "Aksum", "Harar", "Dire", "Nazret", "Bahir", "Mekelle", "Jimma",
}

// Common business suffixes
var businessSuffixes = []string{
	"Trading", "Export", "Import", "Services", "Solutions", "Enterprises", "Group", "Industries", "Corporation", "LLC",
	"PLC", "Limited", "Company", "Ventures", "Holdings", "Consulting", "Technologies", "Systems", "Development", "Investments",
}

// Common industries
var industries = []string{
	"Coffee", "Textile", "Construction", "Agriculture", "Technology", "Tourism", "Transport", "Education", "Healthcare", "Manufacturing",
	"Retail", "Wholesale", "Finance", "Real Estate", "Hospitality", "Energy", "Mining", "Telecom", "Logistics", "Food Processing",
}

func main() {
	// Parse command line flags
	count := flag.Int("count", 100, "Number of business records to seed")
	flag.Parse()

	// Load database configuration from environment
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		databaseURL = "postgres://postgres:postgres@localhost:5432/hubel?sslmode=disable"
	}

	// Connect to database
	conn, err := pgx.Connect(context.Background(), databaseURL)
	if err != nil {
		log.Fatalf("Failed to connect to database: %v", err)
	}
	defer func() {
		if closeErr := conn.Close(context.Background()); closeErr != nil {
			log.Printf("failed to close database connection: %v", closeErr)
		}
	}()

	log.Printf("Connected to database: %s", databaseURL)
	log.Printf("Seeding %d business records...", *count)

	// Seed businesses
	seededCount, err := seedBusinesses(conn, *count)
	if err != nil {
		conn.Close(context.Background())
		log.Fatalf("Failed to seed businesses: %v", err)
	}

	log.Printf("✅ Successfully seeded %d business records!", seededCount)
}

func seedBusinesses(conn *pgx.Conn, count int) (int, error) {
	// Initialize random seed
	rand.NewSource(time.Now().UnixNano())

	// Prepare batch insert
	batchSize := 50
	batchCount := count / batchSize
	if count%batchSize != 0 {
		batchCount++
	}

	seededCount := 0

	for batch := 0; batch < batchCount; batch++ {
		startIdx := batch * batchSize
		endIdx := startIdx + batchSize
		if endIdx > count {
			endIdx = count
		}

		batchCount := endIdx - startIdx
		businesses := generateRandomBusinesses(batchCount)

		// Begin transaction
		tx, err := conn.Begin(context.Background())
		if err != nil {
			return seededCount, fmt.Errorf("failed to begin transaction: %w", err)
		}

		// Insert businesses in batch
		for _, business := range businesses {
			query := `
				INSERT INTO businesses (
					id, tin, registered_name, trade_name, business_type, operational_status,
					registration_date, address, contact_phone, contact_email, created_at, updated_at
				) VALUES (
					$1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12
				)
			`

			_, err := tx.Exec(context.Background(), query,
				business.ID,
				business.TIN,
				business.RegisteredName,
				business.TradeName,
				business.BusinessType,
				business.OperationalStatus,
				business.RegistrationDate,
				business.Address,
				business.ContactPhone,
				business.ContactEmail,
				business.CreatedAt,
				business.UpdatedAt,
			)

			if err != nil {
				if rollbackErr := tx.Rollback(context.Background()); rollbackErr != nil {
					log.Printf("failed to rollback transaction: %v", rollbackErr)
				}
				return seededCount, fmt.Errorf("failed to insert business %s: %w", business.TIN, err)
			}
		}

		// Commit transaction
		if err := tx.Commit(context.Background()); err != nil {
			return seededCount, fmt.Errorf("failed to commit transaction: %w", err)
		}

		seededCount += len(businesses)
		log.Printf("Seeded batch %d/%d (%d records)", batch+1, batchCount, len(businesses))
	}

	return seededCount, nil
}

func generateRandomBusinesses(count int) []Business {
	businesses := make([]Business, count)

	for i := 0; i < count; i++ {
		// Generate contact methods ensuring at least one is present
		contactPhone := generateRandomPhone()
		contactEmail := generateRandomEmail()

		// Ensure at least one contact method exists
		if contactPhone == nil && contactEmail == nil {
			// Force generate at least a phone number
			phone := "+2519"
			for j := 0; j < 8; j++ {
				phone += fmt.Sprintf("%d", rand.Intn(10))
			}
			contactPhone = &phone
		}

		business := Business{
			ID:                uuid.New(),
			TIN:               generateRandomTIN(),
			RegisteredName:    generateRandomBusinessName(),
			TradeName:         generateRandomTradeName(),
			BusinessType:      businessTypes[rand.Intn(len(businessTypes))],
			OperationalStatus: operationalStatuses[rand.Intn(len(operationalStatuses))],
			RegistrationDate:  generateRandomRegistrationDate(),
			Address:           generateRandomAddress(),
			ContactPhone:      contactPhone,
			ContactEmail:      contactEmail,
			CreatedAt:         time.Now(),
			UpdatedAt:         time.Now(),
		}

		businesses[i] = business
	}

	return businesses
}

func generateRandomTIN() string {
	// Generate 10-digit TIN
	tin := ""
	for i := 0; i < 10; i++ {
		tin += fmt.Sprintf("%d", rand.Intn(10))
	}
	return tin
}

func generateRandomBusinessName() string {
	name := businessNames[rand.Intn(len(businessNames))]
	industry := industries[rand.Intn(len(industries))]
	suffix := businessSuffixes[rand.Intn(len(businessSuffixes))]

	// 50% chance to include industry in name
	if rand.Intn(2) == 0 {
		return fmt.Sprintf("%s %s %s", name, industry, suffix)
	}
	return fmt.Sprintf("%s %s", name, suffix)
}

func generateRandomTradeName() *string {
	// 30% chance to have a trade name
	if rand.Intn(10) < 3 {
		name := businessNames[rand.Intn(len(businessNames))]
		industry := industries[rand.Intn(len(industries))]
		suffix := businessSuffixes[rand.Intn(len(businessSuffixes))]

		tradeName := fmt.Sprintf("%s %s", name, industry)
		if rand.Intn(2) == 0 {
			tradeName = fmt.Sprintf("%s %s", tradeName, suffix)
		}
		return &tradeName
	}
	return nil
}

func generateRandomRegistrationDate() time.Time {
	// Generate date between 5 years ago and today
	yearsAgo := rand.Intn(5)
	daysAgo := rand.Intn(365)
	return time.Now().AddDate(-yearsAgo, 0, -daysAgo)
}

func generateRandomAddress() string {
	cities := []string{"Addis Ababa", "Bahir Dar", "Mekelle", "Gondar", "Awasa", "Dire Dawa", "Adama", "Jimma", "Dessie", "Jijiga"}
	streets := []string{"Bole Road", "Churchill Avenue", "Haile Gebrselassie Street", "Meskel Square", "Piasa", "Kazanchis", "CMC Road", "Megenagna", "Saris", "Giot"}

	city := cities[rand.Intn(len(cities))]
	street := streets[rand.Intn(len(streets))]
	building := rand.Intn(100) + 1

	return fmt.Sprintf("%s, Building %d, %s, Ethiopia", street, building, city)
}

func generateRandomPhone() *string {
	// 80% chance to have a phone number
	if rand.Intn(10) < 8 {
		phone := "+2519"
		for i := 0; i < 8; i++ {
			phone += fmt.Sprintf("%d", rand.Intn(10))
		}
		return &phone
	}
	return nil
}

func generateRandomEmail() *string {
	// 70% chance to have an email
	if rand.Intn(10) < 7 {
		name := businessNames[rand.Intn(len(businessNames))]
		domain := industries[rand.Intn(len(industries))]
		tlds := []string{"com", "et", "org", "net", "biz"}
		tld := tlds[rand.Intn(len(tlds))]

		email := fmt.Sprintf("info@%s%s.%s", name, domain, tld)
		return &email
	}
	return nil
}

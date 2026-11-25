package etrade

import "encoding/json"

// ActivityGroup is one SubGroups entry from the portal: an activity code and
// its description. Codes are numeric in the observed payloads.
type ActivityGroup struct {
	Code        int64  `json:"Code"`
	Description string `json:"Description"`
}

// Associate is a manager/owner entry. Photo is inline base64 in the portal
// response and is stripped before anything is persisted.
type Associate struct {
	Position       *string `json:"Position"`
	ManagerName    *string `json:"ManagerName"`
	ManagerNameEng *string `json:"ManagerNameEng"`
	MobilePhone    *string `json:"MobilePhone"`
	RegularPhone   *string `json:"RegularPhone"`
	Photo          *string `json:"Photo"`
}

// AddressInfo is the licence-level address. The portal may return null.
type AddressInfo struct {
	Region       *string `json:"Region"`
	Zone         *string `json:"Zone"`
	Woreda       *string `json:"Woreda"`
	Kebele       *string `json:"Kebele"`
	HouseNo      *string `json:"HouseNo"`
	MobilePhone  *string `json:"MobilePhone"`
	RegularPhone *string `json:"RegularPhone"`
}

// LicenseSummary is one Businesses[] entry on the registration response. Dates
// are M/D/YYYY in English mode; detail calls carry the ISO forms.
type LicenseSummary struct {
	MainGuid                   string          `json:"MainGuid"`
	OwnerTIN                   string          `json:"OwnerTIN"`
	DateRegistered             string          `json:"DateRegistered"`
	TradeNameAmh               *string         `json:"TradeNameAmh"`
	TradesName                 *string         `json:"TradesName"`
	LicenceNumber              string          `json:"LicenceNumber"`
	RenewalDate                string          `json:"RenewalDate"`
	RenewedFrom                string          `json:"RenewedFrom"`
	RenewedTo                  string          `json:"RenewedTo"`
	BusinessLicensingGroupMain json.RawMessage `json:"BusinessLicensingGroupMain"`
	SubGroups                  []ActivityGroup `json:"SubGroups"`
}

// Registration is the response of GetRegistrationInfoByTin.
type Registration struct {
	Tin                 string           `json:"Tin"`
	LegalCondtion       string           `json:"LegalCondtion"`
	RegNo               string           `json:"RegNo"`
	RegDate             string           `json:"RegDate"`
	BusinessName        string           `json:"BusinessName"`
	BusinessNameAmh     string           `json:"BusinessNameAmh"`
	PaidUpCapital       *float64         `json:"PaidUpCapital"`
	AssociateShortInfos []Associate      `json:"AssociateShortInfos"`
	Businesses          []LicenseSummary `json:"Businesses"`
}

// LicenseDetail is the response of GetBusinessByLicenseNo. RenewedTo with
// Lang=en is an ISO timestamp; RenewedToDateString is the M/D/YYYY form.
type LicenseDetail struct {
	MainGuid            string          `json:"MainGuid"`
	OwnerTIN            string          `json:"OwnerTIN"`
	DateRegistered      string          `json:"DateRegistered"`
	TradeName           *string         `json:"TradeName"`
	LicenceNumber       string          `json:"LicenceNumber"`
	Status              int             `json:"Status"`
	StatusDescription   *string         `json:"StatusDescription"`
	Capital             *float64        `json:"Capital"`
	AssociateShortInfos []Associate     `json:"AssociateShortInfos"`
	AddressInfo         *AddressInfo    `json:"AddressInfo"`
	SubGroups           []ActivityGroup `json:"SubGroups"`
	RenewedTo           string          `json:"RenewedTo"`
	RenewedToDateString string          `json:"RenewedToDateString"`
	RenewalDate         string          `json:"RenewalDate"`
	RenewedFrom         string          `json:"RenewedFrom"`
	CancellationDate    *string         `json:"CancellationDate"`
}

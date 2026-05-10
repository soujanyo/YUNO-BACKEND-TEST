package config

// PSPMapping defines how a specific PSP's fields map to our normalized SettlementEntry.
type PSPMapping struct {
	Name             string            `yaml:"name" json:"name"`
	Format           string            `yaml:"format" json:"format"` // "csv", "json", "xml"
	FieldMap         map[string]string `yaml:"field_map" json:"field_map"`
	CompareNetAmount bool              `yaml:"compare_net_amount" json:"compare_net_amount"`
	// DateFormat specifies the timestamp format used by this PSP (Go reference time layout).
	DateFormat string `yaml:"date_format" json:"date_format"`
	// XMLRootElement is the element wrapping each transaction in XML files.
	XMLRootElement string `yaml:"xml_root_element,omitempty" json:"xml_root_element,omitempty"`
}

// DefaultPSPMappings returns the predefined mappings for SkyTrade's three PSPs.
func DefaultPSPMappings() map[string]PSPMapping {
	return map[string]PSPMapping{
		"PSP-A": {
			Name:   "PSP-A",
			Format: "csv",
			FieldMap: map[string]string{
				"txn_id":       "psp_transaction_id",
				"merchant_ref": "merchant_reference",
				"amount":       "gross_amount",
				"fee":          "fee",
				"net":          "net_amount",
				"type":         "type",
				"status":       "status",
				"settled_at":   "settlement_date",
				"currency":     "currency",
			},
			CompareNetAmount: false,
			DateFormat:        "2006-01-02T15:04:05Z",
		},
		"PSP-B": {
			Name:   "PSP-B",
			Format: "json",
			FieldMap: map[string]string{
				"transaction_id": "psp_transaction_id",
				"external_id":    "merchant_reference",
				"total_amount":   "gross_amount",
				"processing_fee": "fee",
				"payout_amount":  "net_amount",
				"txn_type":       "type",
				"state":          "status",
				"processed_date": "settlement_date",
				"ccy":            "currency",
			},
			CompareNetAmount: false,
			DateFormat:        "2006-01-02 15:04:05",
		},
		"PSP-C": {
			Name:   "PSP-C",
			Format: "xml",
			FieldMap: map[string]string{
				"TransactionRef": "psp_transaction_id",
				"MerchRef":       "merchant_reference",
				"Amount":         "gross_amount",
				"ServiceFee":     "fee",
				"SettledAmount":  "net_amount",
				"TransType":      "type",
				"TransStatus":    "status",
				"SettleDate":     "settlement_date",
				"Curr":           "currency",
			},
			CompareNetAmount: false,
			DateFormat:        "02/01/2006 15:04:05",
			XMLRootElement:   "Transaction",
		},
	}
}

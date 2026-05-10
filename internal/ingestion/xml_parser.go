package ingestion

import (
	"encoding/xml"
	"fmt"
	"io"

	"github.com/skytrade/reconciler/internal/config"
	"github.com/skytrade/reconciler/internal/model"
)

// XMLParser handles XML-formatted settlement reports (PSP-C).
type XMLParser struct{}

func (p *XMLParser) Parse(reader io.Reader, pspName string, mapping config.PSPMapping) ([]model.SettlementEntry, error) {
	data, err := io.ReadAll(reader)
	if err != nil {
		return nil, fmt.Errorf("read XML: %w", err)
	}

	// Parse XML into a generic structure to handle arbitrary element names
	rootElement := mapping.XMLRootElement
	if rootElement == "" {
		rootElement = "Transaction"
	}

	type xmlField struct {
		XMLName xml.Name
		Value   string `xml:",chardata"`
	}
	type xmlRecord struct {
		Fields []xmlField `xml:",any"`
	}
	type xmlRoot struct {
		Records []xmlRecord `xml:",any"`
	}

	var root xmlRoot
	if err := xml.Unmarshal(data, &root); err != nil {
		return nil, fmt.Errorf("unmarshal XML: %w", err)
	}

	var entries []model.SettlementEntry
	for i, record := range root.Records {
		raw := make(map[string]string)
		for _, field := range record.Fields {
			raw[field.XMLName.Local] = field.Value
		}

		entry, err := mapToEntry(raw, pspName, mapping)
		if err != nil {
			return nil, fmt.Errorf("record %d: %w", i, err)
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

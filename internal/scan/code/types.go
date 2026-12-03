package code

type FlagReference struct {
	FlagKey       string `json:"flagKey"`
	FilePath      string `json:"filePath"`
	Line          int    `json:"line"`
	Column        int    `json:"column"`
	Kind          string `json:"kind"`
	Method        string `json:"method"`
	DefaultValue  string `json:"defaultValue,omitempty"`
	WrapperName   string `json:"wrapperName,omitempty"`
	VariationType string `json:"variationType,omitempty"`
	KeyConst      string `json:"keyConst,omitempty"`
	VarScope      string `json:"varScope,omitempty"`
}

type WrapperMapping struct {
	ExportName    string `json:"exportName"`
	FlagKey       string `json:"flagKey"`
	DefaultValue  string `json:"defaultValue"`
	VariationType string `json:"variationType,omitempty"`
	KeyConst      string `json:"keyConst,omitempty"`
	FilePath      string `json:"filePath"`
	Line          int    `json:"line"`
}

type ScanStats struct {
	FilesScanned int `json:"filesScanned"`
}

type ScanResult struct {
	References []FlagReference  `json:"references"`
	Wrappers   []WrapperMapping `json:"wrappers"`
	Stats      ScanStats        `json:"stats"`
}

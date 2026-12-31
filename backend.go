package opcda

import (
	"github.com/huskar-t/opcda/com"
)

type commonBackend interface {
	GetLocaleID() (uint32, error)
	SetLocaleID(uint32) error
	QueryAvailableLocaleIDs() ([]uint32, error)
	GetErrorString(uint32) (string, error)
	SetClientName(string) error
}

type propertiesBackend interface {
	QueryAvailableProperties(string) ([]uint32, []string, []uint16, error)
	GetItemProperties(string, []uint32) ([]interface{}, []int32, error)
	LookupItemIDs(string, []uint32) ([]string, []int32, error)
}

type browserBackend interface {
	QueryOrganization() (com.OPCNAMESPACETYPE, error)
	ChangeBrowsePosition(com.OPCBROWSEDIRECTION, string) error
	BrowseOPCItemIDs(com.OPCBROWSETYPE, string, uint16, uint32) ([]string, error)
	GetItemID(string) (string, error)
	Release() uint32
}

type groupStateBackend interface {
	GetState() (uint32, bool, string, int32, float32, uint32, uint32, uint32, error)
	SetState(*uint32, *int32, *int32, *float32, *uint32, *uint32) (uint32, error)
	SetName(string) error
}

type itemBackend interface {
	AddItems([]com.TagOPCITEMDEF) ([]com.TagOPCITEMRESULTStruct, []int32, error)
	ValidateItems([]com.TagOPCITEMDEF, bool) ([]com.TagOPCITEMRESULTStruct, []int32, error)
	RemoveItems([]uint32) ([]int32, error)
	SetActiveState([]uint32, bool) ([]int32, error)
	SetClientHandles([]uint32, []uint32) ([]int32, error)
	SetDatatypes([]uint32, []com.VT) ([]int32, error)
	Release() uint32
}

// connectionBackend is installed by the integration test runner before any
// test is started. The native COM backend remains the default.
type connectionBackend interface {
	connect(string, string) (*OPCServer, error)
	discover(string, int) ([]*ServerInfo, error)
	resolve(string, string, int) (*[16]byte, error)
}

var testConnectionBackend connectionBackend

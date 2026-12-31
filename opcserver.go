package opcda

import (
	"errors"
	"fmt"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/huskar-t/opcda/com"
	"github.com/huskar-t/opcda/internal/dcom"
	"golang.org/x/sys/windows/registry"

	"golang.org/x/sys/windows"
)

type OPCServer struct {
	iServer       *com.IOPCServer
	pure          *dcom.Session
	callbacks     *dcom.CallbackHost
	shutdown      *dcom.Subscription
	shutdownStop  func()
	shutdownDone  chan struct{}
	shutdownMu    sync.RWMutex
	shutdownChans []chan string
	iCommon       commonBackend
	iItemProperty propertiesBackend
	groups        *OPCGroups
	Name          string
	Node          string
	clientName    string
	location      com.CLSCTX

	lifecycle    sync.Mutex
	disconnected bool
	container    *com.IConnectionPointContainer
	point        *com.IConnectionPoint
	event        *ShutdownEventReceiver
	cookie       uint32
}

// Connect connect to OPC server
func Connect(progID, node string) (opcServer *OPCServer, err error) {
	if testConnectionBackend != nil {
		return testConnectionBackend.connect(progID, node)
	}
	location := com.CLSCTX_LOCAL_SERVER
	if !com.IsLocal(node) {
		location = com.CLSCTX_REMOTE_SERVER
	}
	clsid, err := getClsID(progID, node, location)
	if err != nil {
		return nil, NewOPCWrapperError("get clsid", err)
	}
	iUnknownServer, err := com.MakeCOMObjectEx(node, location, clsid, &com.IID_IOPCServer)
	if err != nil {
		return nil, NewOPCWrapperError("make com object IOPCServer", err)
	}
	defer func() {
		if err != nil {
			iUnknownServer.Release()
		}
	}()
	var iUnknownCommon *com.IUnknown
	err = iUnknownServer.QueryInterface(&com.IID_IOPCCommon, unsafe.Pointer(&iUnknownCommon))
	if err != nil {
		return nil, NewOPCWrapperError("server query interface IOPCCommon", err)
	}
	defer func() {
		if err != nil {
			iUnknownCommon.Release()
		}
	}()
	var iUnknownItemProperties *com.IUnknown
	err = iUnknownServer.QueryInterface(&com.IID_IOPCItemProperties, unsafe.Pointer(&iUnknownItemProperties))
	if err != nil {
		return nil, NewOPCWrapperError("server query interface IOPCItemProperties", err)
	}
	defer func() {
		if err != nil {
			iUnknownItemProperties.Release()
		}
	}()
	server := &com.IOPCServer{IUnknown: iUnknownServer}
	common := &com.IOPCCommon{IUnknown: iUnknownCommon}
	itemProperties := &com.IOPCItemProperties{IUnknown: iUnknownItemProperties}
	opcServer = &OPCServer{
		iServer:       server,
		iCommon:       common,
		iItemProperty: itemProperties,
		Name:          progID,
		Node:          node,
		location:      location,
	}
	opcServer.groups = NewOPCGroups(opcServer)
	return opcServer, nil
}

func getClsID(progID, node string, location com.CLSCTX) (clsid *windows.GUID, err error) {
	if location == com.CLSCTX_LOCAL_SERVER {
		id, err := windows.GUIDFromString(progID)
		if err != nil {
			return nil, NewOPCWrapperError("windows.GUIDFromString", err)
		}
		return &id, nil
	} else {
		var errorList []error
		// try get clsid from server list
		clsid, err = getClsIDFromServerListV2(progID, node, location)
		if err == nil {
			return clsid, nil
		}
		errorList = append(errorList, fmt.Errorf("get clsid from server list v2 error: %w", err))
		// try v1
		clsid, err = getClsIDFromServerListV1(progID, node, location)
		if err == nil {
			return clsid, nil
		}
		errorList = append(errorList, fmt.Errorf("get clsid from server list v1 error: %w", err))
		if testConnectionBackend != nil {
			return nil, errors.Join(errorList...)
		}
		// try get clsid from windows reg
		clsid, err = getClsIDFromReg(progID, node)
		if err == nil {
			return clsid, nil
		}
		errorList = append(errorList, fmt.Errorf("get clsid from reg error: %w", err))
		return nil, errors.Join(errorList...)
	}
}

func getClsIDFromServerListV2(progID, node string, location com.CLSCTX) (*windows.GUID, error) {
	if testConnectionBackend != nil {
		id, err := testConnectionBackend.resolve(progID, node, 2)
		if err != nil {
			return nil, err
		}
		guid := wireGUID(*id)
		return &guid, nil
	}
	iCatInfo, err := com.MakeCOMObjectEx(node, location, &com.CLSID_OpcServerList, &com.IID_IOPCServerList2)
	if err != nil {
		return nil, err
	}
	defer iCatInfo.Release()
	sl := &com.IOPCServerList2{IUnknown: iCatInfo}
	clsid, err := sl.CLSIDFromProgID(progID)
	if err != nil {
		return nil, err
	}
	return clsid, nil
}

func getClsIDFromServerListV1(progID, node string, location com.CLSCTX) (*windows.GUID, error) {
	if testConnectionBackend != nil {
		id, err := testConnectionBackend.resolve(progID, node, 1)
		if err != nil {
			return nil, err
		}
		guid := wireGUID(*id)
		return &guid, nil
	}
	iCatInfo, err := com.MakeCOMObjectEx(node, location, &com.CLSID_OpcServerList, &com.IID_IOPCServerList)
	if err != nil {
		return nil, err
	}
	defer iCatInfo.Release()
	sl := &com.IOPCServerList{IUnknown: iCatInfo}
	clsid, err := sl.CLSIDFromProgID(progID)
	if err != nil {
		return nil, err
	}
	return clsid, nil
}

func getClsIDFromReg(progID, node string) (*windows.GUID, error) {
	var clsid *windows.GUID
	var err error
	hKey, err := registry.OpenRemoteKey(node, registry.CLASSES_ROOT)
	if err != nil {
		return nil, err
	}
	defer hKey.Close()

	hProgIDKey, err := registry.OpenKey(hKey, progID, registry.READ)
	if err != nil {
		return nil, err
	}
	defer hProgIDKey.Close()
	_, clsid, err = getClsidFromProgIDKey(hProgIDKey)
	return clsid, err
}

func getClsidFromProgIDKey(hProgIDKey registry.Key) (string, *windows.GUID, error) {
	hClsidKey, err := registry.OpenKey(hProgIDKey, "CLSID", registry.READ)
	if err != nil {
		return "", nil, err
	}
	defer hClsidKey.Close()
	clsidStr, _, err := hClsidKey.GetStringValue("")
	if err != nil {
		return "", nil, err
	}
	clsid, err := windows.GUIDFromString(clsidStr)
	return clsidStr, &clsid, err
}

type ServerInfo struct {
	ProgID       string
	ClsStr       string
	VerIndProgID string
	ClsID        *windows.GUID
}

// GetOPCServers get OPC servers from node
func GetOPCServers(node string) ([]*ServerInfo, error) {
	var errorList []error
	result, err := getServersFromOpcServerListV2(node)
	if err == nil {
		return result, nil
	}
	errorList = append(errorList, fmt.Errorf("get servers from opc server list v2 error: %w", err))
	// try v1
	result, err = getServersFromOpcServerListV1(node)
	if err == nil {
		return result, nil
	}
	errorList = append(errorList, fmt.Errorf("get servers from opc server list v1 error: %w", err))
	if testConnectionBackend != nil {
		return nil, errors.Join(errorList...)
	}
	// try windows reg
	result, err = getServersFromReg(node)
	if err == nil {
		return result, nil
	}
	errorList = append(errorList, fmt.Errorf("get servers from reg error: %w", err))
	return nil, errors.Join(errorList...)
}

func getServersFromOpcServerListV2(node string) ([]*ServerInfo, error) {
	if testConnectionBackend != nil {
		return testConnectionBackend.discover(node, 2)
	}
	location := com.CLSCTX_LOCAL_SERVER
	if !com.IsLocal(node) {
		location = com.CLSCTX_REMOTE_SERVER
	}
	iCatInfo, err := com.MakeCOMObjectEx(node, location, &com.CLSID_OpcServerList, &com.IID_IOPCServerList2)
	if err != nil {
		return nil, NewOPCWrapperError("make com object IOPCServerListV2", err)
	}
	cids := []windows.GUID{IID_CATID_OPCDAServer10, IID_CATID_OPCDAServer20}
	defer iCatInfo.Release()
	sl := &com.IOPCServerList2{IUnknown: iCatInfo}
	iEnum, err := sl.EnumClassesOfCategories(cids, nil)
	if err != nil {
		return nil, NewOPCWrapperError("enum classes of categories with IOPCServerListV2", err)
	}
	defer iEnum.Release()
	return collectServers("IOPCServerListV2", iEnum.Next, func(id *windows.GUID) (*ServerInfo, error) {
		return getServer(sl, id)
	})
}

func getServersFromOpcServerListV1(node string) ([]*ServerInfo, error) {
	if testConnectionBackend != nil {
		return testConnectionBackend.discover(node, 1)
	}
	location := com.CLSCTX_LOCAL_SERVER
	if !com.IsLocal(node) {
		location = com.CLSCTX_REMOTE_SERVER
	}
	iCatInfo, err := com.MakeCOMObjectEx(node, location, &com.CLSID_OpcServerList, &com.IID_IOPCServerList)
	if err != nil {
		return nil, NewOPCWrapperError("make com object IOPCServerListV1", err)
	}
	cids := []windows.GUID{IID_CATID_OPCDAServer10, IID_CATID_OPCDAServer20}
	defer iCatInfo.Release()
	sl := &com.IOPCServerList{IUnknown: iCatInfo}
	iEnum, err := sl.EnumClassesOfCategories(cids, nil)
	if err != nil {
		return nil, NewOPCWrapperError("enum classes of categories with IOPCServerListV1", err)
	}
	defer iEnum.Release()
	return collectServers("IOPCServerListV1", iEnum.Next, func(id *windows.GUID) (*ServerInfo, error) {
		return getServerV1(sl, id)
	})
}

// Next returns S_FALSE at the end of a COM enumeration. Other failures
// must reach the caller so it can try the remaining discovery methods.
func collectServers(version string, next func(uint32, *windows.GUID, *uint32) error, resolve func(*windows.GUID) (*ServerInfo, error)) ([]*ServerInfo, error) {
	var result []*ServerInfo
	for {
		var id windows.GUID
		var fetched uint32
		err := next(1, &id, &fetched)
		if errors.Is(err, syscall.Errno(1)) { // S_FALSE
			return result, nil
		}
		if err != nil {
			return nil, NewOPCWrapperError(version+" Next", err)
		}
		server, err := resolve(&id)
		if err != nil {
			return nil, NewOPCWrapperError(version+" getServer", err)
		}
		result = append(result, server)
	}
}

func getServersFromReg(node string) ([]*ServerInfo, error) {
	var result []*ServerInfo
	var err error
	hKey, err := registry.OpenRemoteKey(node, registry.CLASSES_ROOT)
	if err != nil {
		return nil, err
	}
	defer hKey.Close()
	tsKeys, err := hKey.ReadSubKeyNames(-1)
	if err != nil {
		return nil, NewOPCWrapperError("ReadSubKeyNames", err)
	}
	for _, tsKey := range tsKeys {
		info := getServersFromKey(hKey, tsKey)
		if info != nil {
			result = append(result, info)
		}
	}
	return result, nil
}

func getServersFromKey(hKey registry.Key, progID string) *ServerInfo {
	hProgIDKey, err := registry.OpenKey(hKey, progID, registry.READ)
	if err != nil {
		return nil
	}
	defer hProgIDKey.Close()
	hOPCKey, err := registry.OpenKey(hProgIDKey, "OPC", registry.READ)
	if err != nil {
		return nil
	}
	defer hOPCKey.Close()
	clsidStr, clsid, err := getClsidFromProgIDKey(hProgIDKey)
	if err != nil {
		return nil
	}
	return &ServerInfo{
		ProgID:       progID,
		ClsStr:       clsidStr,
		VerIndProgID: progID,
		ClsID:        clsid,
	}
}

func getServer(sl *com.IOPCServerList2, classID *windows.GUID) (*ServerInfo, error) {
	progID, userType, VerIndProgID, err := sl.GetClassDetails(classID)
	if err != nil {
		return nil, fmt.Errorf("FAILED to get prog ID from class ID: %w", err)
	}
	defer func() {
		com.CoTaskMemFree(unsafe.Pointer(progID))
		com.CoTaskMemFree(unsafe.Pointer(userType))
		com.CoTaskMemFree(unsafe.Pointer(VerIndProgID))
	}()
	clsStr := classID.String()
	return &ServerInfo{
		ProgID:       windows.UTF16PtrToString(progID),
		ClsStr:       clsStr,
		ClsID:        classID,
		VerIndProgID: windows.UTF16PtrToString(VerIndProgID),
	}, nil
}

func getServerV1(sl *com.IOPCServerList, classID *windows.GUID) (*ServerInfo, error) {
	progID, userType, err := sl.GetClassDetails(classID)
	if err != nil {
		return nil, fmt.Errorf("FAILED to get prog ID from class ID: %w", err)
	}
	defer func() {
		com.CoTaskMemFree(unsafe.Pointer(progID))
		com.CoTaskMemFree(unsafe.Pointer(userType))
	}()
	clsStr := classID.String()
	return &ServerInfo{
		ProgID:       windows.UTF16PtrToString(progID),
		ClsStr:       clsStr,
		ClsID:        classID,
		VerIndProgID: "",
	}, nil
}

// GetLocaleID get locale ID
func (s *OPCServer) GetLocaleID() (uint32, error) {
	localeID, err := s.iCommon.GetLocaleID()
	return localeID, err
}

// GetStartTime Returns the time the server started running
func (s *OPCServer) GetStartTime() (time.Time, error) {
	status, err := s.status()
	if err != nil {
		return time.Time{}, err
	}
	return status.StartTime, nil
}

// GetCurrentTime Returns the current time from the server
func (s *OPCServer) GetCurrentTime() (time.Time, error) {
	status, err := s.status()
	if err != nil {
		return time.Time{}, err
	}
	return status.CurrentTime, nil
}

// GetLastUpdateTime Returns the last update time from the server
func (s *OPCServer) GetLastUpdateTime() (time.Time, error) {
	status, err := s.status()
	if err != nil {
		return time.Time{}, err
	}
	return status.LastUpdateTime, nil
}

// GetMajorVersion Returns the major part of the server version number
func (s *OPCServer) GetMajorVersion() (uint16, error) {
	status, err := s.status()
	if err != nil {
		return 0, err
	}
	return status.MajorVersion, nil
}

// GetMinorVersion Returns the minor part of the server version number
func (s *OPCServer) GetMinorVersion() (uint16, error) {
	status, err := s.status()
	if err != nil {
		return 0, err
	}
	return status.MinorVersion, nil
}

// GetBuildNumber Returns the build number of the server
func (s *OPCServer) GetBuildNumber() (uint16, error) {
	status, err := s.status()
	if err != nil {
		return 0, err
	}
	return status.BuildNumber, nil
}

// GetVendorInfo Returns the vendor information string for the server
func (s *OPCServer) GetVendorInfo() (string, error) {
	status, err := s.status()
	if err != nil {
		return "", err
	}
	return status.VendorInfo, nil
}

// GetServerState Returns the server’s state
func (s *OPCServer) GetServerState() (com.OPCServerState, error) {
	status, err := s.status()
	if err != nil {
		return 0, err
	}
	return status.ServerState, nil
}

// SetLocaleID set locale ID
func (s *OPCServer) SetLocaleID(localeID uint32) error {
	return s.iCommon.SetLocaleID(localeID)
}

// GetBandwidth Returns the bandwidth of the server
func (s *OPCServer) GetBandwidth() (uint32, error) {
	status, err := s.status()
	if err != nil {
		return 0, err
	}
	return status.BandWidth, nil
}

// GetOPCGroups get a collection of OPCGroup objects
func (s *OPCServer) GetOPCGroups() *OPCGroups {
	return s.groups
}

// GetServerName Returns the server name of the server that the client connected to via Connect().
func (s *OPCServer) GetServerName() string {
	return s.Name
}

// GetServerNode Returns the node name of the server that the client connected to via Connect().
func (s *OPCServer) GetServerNode() string {
	return s.Node
}

// GetClientName Returns the client name of the client
func (s *OPCServer) GetClientName() string {
	return s.clientName
}

// SetClientName Sets the client name of the client
func (s *OPCServer) SetClientName(clientName string) error {
	err := s.iCommon.SetClientName(clientName)
	if err != nil {
		return err
	}
	s.clientName = clientName
	return nil
}

type PropertyDescription struct {
	PropertyID   int32
	Description  string
	DataType     int16
	AccessRights int16
}

// CreateBrowser Creates an OPCBrowser object
func (s *OPCServer) CreateBrowser() (*OPCBrowser, error) {
	return NewOPCBrowser(s)
}

// GetErrorString Converts an error number to a readable string
func (s *OPCServer) GetErrorString(errorCode int32) (string, error) {
	return s.iCommon.GetErrorString(uint32(errorCode))
}

// QueryAvailableLocaleIDs Return the available LocaleIDs for this server/client session
func (s *OPCServer) QueryAvailableLocaleIDs() ([]uint32, error) {
	return s.iCommon.QueryAvailableLocaleIDs()
}

// QueryAvailableProperties Return a list of ID codes and Descriptions for the available properties for this ItemID
func (s *OPCServer) QueryAvailableProperties(itemID string) (pPropertyIDs []uint32, ppDescriptions []string, ppvtDataTypes []uint16, err error) {
	return s.iItemProperty.QueryAvailableProperties(itemID)
}

// GetItemProperties Return a list of the current data values for the passed ID codes.
func (s *OPCServer) GetItemProperties(itemID string, propertyIDs []uint32) (data []interface{}, errors []error, err error) {
	var errs []int32
	data, errs, err = s.iItemProperty.GetItemProperties(itemID, propertyIDs)
	if err != nil {
		return nil, nil, err
	}
	errors = s.errors(errs)
	return data, errors, nil
}

// LookupItemIDs Return a list of ItemIDs (if available) for each of the passed ID codes.
// have not tested because simulator return error
func (s *OPCServer) LookupItemIDs(itemID string, propertyIDs []uint32) ([]string, []error, error) {
	ItemIDs, errs, err := s.iItemProperty.LookupItemIDs(itemID, propertyIDs)
	if err != nil {
		return nil, nil, err
	}
	errors := s.errors(errs)
	return ItemIDs, errors, nil
}

func (s *OPCServer) errors(errs []int32) []error {
	errors := make([]error, len(errs))
	for i, e := range errs {
		if e < 0 {
			errStr, _ := s.GetErrorString(e)
			errors[i] = &OPCError{
				ErrorCode:    e,
				ErrorMessage: errStr,
			}
		}
	}
	return errors
}

// RegisterServerShutDown subscribes to server shutdown notifications.
// Keep ch open until Disconnect returns.
func (s *OPCServer) RegisterServerShutDown(ch chan string) error {
	if ch == nil {
		return errors.New("shutdown callback channel is nil")
	}
	s.lifecycle.Lock()
	defer s.lifecycle.Unlock()
	if s.disconnected {
		return errors.New("OPC server has been disconnected")
	}
	if s.pure != nil {
		return s.registerPureShutdown(ch)
	}
	if s.event != nil {
		s.event.AddReceiver(ch)
		return nil
	}

	var iUnknownContainer *com.IUnknown
	err := s.iServer.IUnknown.QueryInterface(&com.IID_IConnectionPointContainer, unsafe.Pointer(&iUnknownContainer))
	if err != nil {
		return NewOPCWrapperError("query interface IConnectionPointContainer", err)
	}
	container := &com.IConnectionPointContainer{IUnknown: iUnknownContainer}
	point, err := container.FindConnectionPoint(&IID_IOPCShutdown)
	if err != nil {
		container.Release()
		return NewOPCWrapperError("container find connect point", err)
	}
	event := NewShutdownEventReceiver()
	event.AddReceiver(ch)
	cookie, err := point.Advise((*com.IUnknown)(unsafe.Pointer(event)))
	if err != nil {
		point.Release()
		container.Release()
		return NewOPCWrapperError("point advise", err)
	}
	s.container, s.point, s.event, s.cookie = container, point, event, cookie
	return nil
}

var coDisconnectObject = windows.NewLazySystemDLL("ole32.dll").NewProc("CoDisconnectObject")

// A dead server can leave a marshaled reference to the client-side stub.
// Disconnect it locally if the server could not unadvise the callback.
func disconnectCallback(callback unsafe.Pointer) error {
	result, _, _ := coDisconnectObject.Call(uintptr(callback), 0)
	if int32(result) < 0 {
		return syscall.Errno(uint32(result))
	}
	return nil
}

// Disconnect from OPC server
func (s *OPCServer) Disconnect() error {
	s.lifecycle.Lock()
	defer s.lifecycle.Unlock()
	if s.disconnected {
		return nil
	}
	s.disconnected = true
	if s.pure != nil {
		return s.disconnectPure()
	}
	if s.event != nil {
		s.event.clearReceivers()
	}
	var err error
	if s.point != nil {
		err = s.point.Unadvise(s.cookie)
		if err != nil && s.event != nil {
			if cleanupErr := disconnectCallback(unsafe.Pointer(s.event)); cleanupErr != nil {
				err = errors.Join(err, NewOPCWrapperError("disconnect shutdown callback", cleanupErr))
			}
		}
		s.point.Release()
	}
	if s.container != nil {
		s.container.Release()
	}
	if s.groups != nil {
		s.groups.Release()
	}
	if s.iItemProperty != nil {
		s.iItemProperty.(*com.IOPCItemProperties).Release()
	}
	if s.iCommon != nil {
		s.iCommon.(*com.IOPCCommon).Release()
	}
	if s.iServer != nil {
		s.iServer.Release()
	}
	return err
}

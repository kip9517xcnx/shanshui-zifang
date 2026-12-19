package wallet

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/shanshuiapi/shanshui-zifang/internal/atomicfile"
	"github.com/shanshuiapi/shanshui-zifang/internal/portablevault"
)

type Account struct {
	ID, Name string
	Damaged  bool `json:",omitempty"`
}

var errWalletCorrupt = errors.New("钱包文件不完整")

type RepairRequired struct{ ID string }

func (e *RepairRequired) Error() string {
	return "已有钱包记录损坏，请确认是否保留原件并恢复"
}

type diskWallet struct {
	Name        string
	Keys, State []byte
}
type accountState struct {
	QuickUsage               map[string]quickUsage `json:",omitempty"`
	Quick                    QuickSettings         `json:",omitempty"`
	Batches                  []BatchTask           `json:",omitempty"`
	PIN                      paymentPIN
	TestNetworks             map[string]bool
	ID, RouteID, LastNetwork string
	AssetVersion             int
	BSCDepositVersion        int
	Tokens                   map[string][]Asset
	Networks                 []CustomNetwork
	APISettings              map[string]walletAPIConfig `json:",omitempty"`
	Count, Active            uint32
	AccountNames             map[uint32]string       `json:",omitempty"` // Keys are one-based account numbers.
	Rentals                  map[string]RentalPreset `json:",omitempty"`
	Cache                    map[string]Snapshot
	Payments                 []Entry
}

// The unlocked session holds addresses and a key for the journal. Spending
// and backup require opening the separately encrypted mnemonic again.
type Vault struct {
	dir          string
	account      Account
	addresses    Addresses
	branches     publicBranches
	file         diskWallet
	data         accountState
	journal      *portablevault.Session
	transactions transactionIndex
}

func NewVault(dir string) *Vault { return &Vault{dir: dir} }
func (v *Vault) path(id string) (string, error) {
	b, err := hex.DecodeString(id)
	if err != nil || len(b) != 16 || id != hex.EncodeToString(b) {
		return "", errors.New("钱包编号无效")
	}
	return filepath.Join(v.dir, id+".wallet"), nil
}
func (v *Vault) List() ([]Account, error) {
	out := []Account{}
	files, err := os.ReadDir(v.dir)
	if os.IsNotExist(err) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		if f.IsDir() || filepath.Ext(f.Name()) != ".wallet" {
			continue
		}
		id := strings.TrimSuffix(f.Name(), ".wallet")
		if _, err := v.path(id); err != nil {
			continue
		}
		file, err := v.read(id)
		if err != nil || !file.readableHeaders() {
			out = append(out, Account{ID: id, Name: "钱包 · " + id[:8], Damaged: true})
			continue
		}
		out = append(out, Account{ID: id, Name: file.Name})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}
func (v *Vault) read(id string) (diskWallet, error) {
	var f diskWallet
	p, err := v.path(id)
	if err != nil {
		return f, err
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return f, err
	}
	return decodeWallet(raw)
}
func decodeWallet(raw []byte) (diskWallet, error) {
	var f diskWallet
	err := json.Unmarshal(raw, &f)
	if err != nil || len(f.Keys) == 0 || len(f.State) == 0 {
		return f, errWalletCorrupt
	}
	return f, nil
}

func (f diskWallet) readableHeaders() bool {
	for _, envelope := range [][]byte{f.Keys, f.State} {
		if _, err := portablevault.MetadataOf(envelope); err != nil {
			return false
		}
	}
	return true
}
func (v *Vault) write(id string, f diskWallet) error {
	p, err := v.path(id)
	if err != nil {
		return err
	}
	return publishWallet(p, f, atomicfile.Write)
}

func publishWallet(path string, f diskWallet, publish func(string, []byte) error) error {
	raw, err := json.Marshal(f)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	return publish(path, raw)
}
func journalPassword(s secret) string {
	seed := s.seed()
	defer clear(seed)
	h := sha256.New()
	h.Write([]byte("shanshui-wallet-journal-v1"))
	h.Write(seed)
	return hex.EncodeToString(h.Sum(nil))
}
func (s secret) clear() { clear(s.Words); clear(s.Extension) }
func openSecretSession(data []byte, password string) (secret, *portablevault.Session, error) {
	keys, raw, err := portablevault.OpenSession(data, password)
	if err != nil {
		return secret{}, nil, errors.New("钱包密码不正确，或密钥文件已损坏")
	}
	defer clear(raw)
	var s secret
	if err = json.Unmarshal(raw, &s); err != nil {
		keys.Close()
		s.clear()
		return secret{}, nil, errors.New("密钥数据损坏")
	}
	return s, keys, nil
}
func openSecret(data []byte, password string) (secret, error) {
	s, keys, err := openSecretSession(data, password)
	keys.Close()
	return s, err
}
func (v *Vault) SaveWallet(name, phrase, extension, password string, restore bool, count uint32) error {
	return v.saveWallet(name, phrase, extension, password, restore, count, "")
}
func (v *Vault) saveWallet(name, phrase, extension, password string, restore bool, count uint32, repairID string) error {
	if count > 1<<31 {
		return errors.New("账户编号超出范围")
	}
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 60 {
		return errors.New("请输入 1 至 60 字的钱包名称")
	}
	if utf8.RuneCountInString(password) < 10 {
		return errors.New("钱包密码至少需要 10 个字符")
	}
	s, err := importSecret(phrase, extension)
	if err != nil {
		return err
	}
	defer s.clear()
	id := s.id()
	jp := journalPassword(s)
	if repairID != "" && (!restore || repairID != id) {
		return errors.New("助记词或 BIP39 附加口令与待恢复的钱包不符")
	}
	path, _ := v.path(id)
	original, err := os.ReadFile(path)
	data := accountState{ID: id, AssetVersion: 1, BSCDepositVersion: bscDepositVersion, Cache: map[string]Snapshot{}}
	publish := atomicfile.Create
	if err == nil {
		if !restore {
			return errors.New("此钱包已存在")
		}
		file, fileErr := decodeWallet(original)
		state, stateErr := recoverWalletState(file.State, id, jp)
		if repairID == "" && (fileErr != nil || stateErr != nil || !file.readableHeaders()) {
			return &RepairRequired{ID: id}
		}
		if repairID != "" {
			if err := preserveDamagedWallet(path, original); err != nil {
				return err
			}
		}
		if stateErr == nil {
			data = state
		}
		publish = atomicfile.Write
	} else if !os.IsNotExist(err) {
		return err
	} else if repairID != "" {
		return errors.New("待恢复的钱包文件已移动")
	}

	data.migrateAssets()
	data.Count = max(data.Count, count, 1)
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	defer clear(raw)
	keys, err := portablevault.SealPassword(raw, password, portablevault.DefaultParams())
	if err != nil {
		return err
	}
	journal, err := json.Marshal(data)
	if err != nil {
		return err
	}
	defer clear(journal)
	state, err := portablevault.SealPassword(journal, jp, portablevault.DefaultParams())
	if err != nil {
		return err
	}
	f := diskWallet{name, keys, state}
	next, err := v.load(id, f, s, jp)
	if err != nil {
		return err
	}
	if err = publishWallet(path, f, publish); err != nil {
		next.Lock()
		return err
	}
	v.replace(next)
	return nil
}
func recoverWalletState(encrypted []byte, id, password string) (accountState, error) {
	plain, err := portablevault.Open(encrypted, password)
	if err != nil {
		return accountState{}, err
	}
	defer clear(plain)
	return decodeAccountState(plain, id)
}

func decodeAccountState(raw []byte, id string) (accountState, error) {
	var data accountState
	if err := json.Unmarshal(raw, &data); err != nil || data.ID != id || data.Cache == nil {
		return data, errWalletCorrupt
	}
	data.Count = max(data.Count, 1)
	if data.Active >= data.Count || data.Count > 1<<31 {
		return data, errors.New("钱包账户编号无效")
	}
	data.migrateBSCDeposits()
	return data, nil
}

// A retry after an interruption reuses the identical preserved original.
func preserveDamagedWallet(path string, raw []byte) error {
	sum := sha256.Sum256(raw)
	backup := path + ".damaged-" + hex.EncodeToString(sum[:8]) + ".bak"
	if err := atomicfile.CreateOrVerify(backup, raw); err != nil {
		return fmt.Errorf("损坏原件备份失败，已停止恢复：%w", err)
	}
	return nil
}
func (v *Vault) Unlock(id, password string) error {
	f, err := v.read(id)
	if err != nil {
		return err
	}
	s, keys, err := openSecretSession(f.Keys, password)
	if err != nil {
		return err
	}
	defer keys.Close()
	defer s.clear()
	journalPass := journalPassword(s)
	next, err := v.load(id, f, s, journalPass)
	if err != nil {
		return err
	}
	if err := next.upgradeOnUnlock(keys, password, journalPass); err != nil {
		logKDFRetry(err)
	}
	v.replace(next)
	return nil
}
func (v *Vault) load(id string, f diskWallet, s secret, journalPass string) (*Vault, error) {
	if s.id() != id {
		return nil, errors.New("钱包文件身份不匹配")
	}
	branches, err := s.publicBranches()
	if err != nil {
		return nil, err
	}
	j, raw, err := portablevault.OpenSession(f.State, journalPass)
	if err != nil {
		return nil, err
	}
	defer clear(raw)
	data, err := decodeAccountState(raw, id)
	if err != nil {
		j.Close()
		return nil, err
	}
	addresses, err := branches.at(data.Active)
	if err != nil {
		j.Close()
		return nil, err
	}
	return &Vault{
		dir: v.dir, account: Account{ID: id, Name: f.Name}, file: f, data: data,
		journal: j, branches: branches, addresses: addresses,
	}, nil
}
func (v *Vault) replace(next *Vault) {
	v.Lock()
	*v = *next
}
func (v *Vault) Lock() { v.journal.Close(); *v = Vault{dir: v.dir} }
func (v *Vault) change(edit func(*accountState)) error {
	if v.journal == nil {
		return errors.New("钱包已锁定")
	}
	next := v.data
	next.Cache = maps.Clone(next.Cache)
	next.Batches = slices.Clone(next.Batches)
	next.Rentals = maps.Clone(next.Rentals)
	next.APISettings = maps.Clone(next.APISettings)
	next.Payments = slices.Clone(next.Payments)
	next.Tokens = maps.Clone(next.Tokens)
	next.TestNetworks = maps.Clone(next.TestNetworks)
	next.Networks = slices.Clone(next.Networks)
	edit(&next)
	return v.saveState(next)
}
func (v *Vault) saveState(next accountState) error {
	raw, err := json.Marshal(next)
	if err != nil {
		return err
	}
	defer clear(raw)
	state, err := v.journal.Seal(raw)
	if err != nil {
		return err
	}
	f := v.file
	f.State = state
	if err = v.write(next.ID, f); err != nil {
		return err
	}
	v.file = f
	v.data = next
	v.transactions = transactionIndex{}
	return nil
}

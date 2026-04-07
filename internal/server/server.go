package server

import (
	"encoding/json"
	"fmt"
	"github.com/stockyard-dev/stockyard-checkout/internal/store"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
)

type Server struct {
	store   *store.Store
	port    int
	limits  Limits
	mux     *http.ServeMux
	dataDir string
	pCfg    map[string]json.RawMessage
}

func New(s *store.Store, port int, limits Limits, dataDir string) *Server {
	srv := &Server{store: s, port: port, limits: limits, mux: http.NewServeMux(), dataDir: dataDir}
	srv.loadPersonalConfig()
	srv.routes()
	return srv
}

func (s *Server) Start() error { return http.ListenAndServe(fmt.Sprintf(":%d", s.port), s.mux) }

func (s *Server) routes() {
	s.mux.HandleFunc("GET /api/items", s.hListItems)
	s.mux.HandleFunc("POST /api/items", s.hCreateItem)
	s.mux.HandleFunc("DELETE /api/items/{id}", s.hDeleteItem)
	s.mux.HandleFunc("POST /api/checkout", s.hCheckOut)
	s.mux.HandleFunc("POST /api/checkin/{id}", s.hCheckIn)
	s.mux.HandleFunc("GET /api/loans", s.hListLoans)
	s.mux.HandleFunc("GET /api/stats", s.hStats)
	s.mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		j(w, 200, map[string]string{"status": "ok", "product": "checkout"})
	})
	s.mux.HandleFunc("GET /api/limits", func(w http.ResponseWriter, r *http.Request) { j(w, 200, s.limits) })
	s.mux.HandleFunc("GET /ui", s.hUI)
	s.mux.HandleFunc("GET /ui/", s.hUI)
	s.mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			http.Redirect(w, r, "/ui", 307)
			return
		}
		http.NotFound(w, r)
	})
	s.mux.HandleFunc("GET /api/config", s.configHandler)
	s.mux.HandleFunc("GET /api/extras/{resource}", s.listExtras)
	s.mux.HandleFunc("GET /api/extras/{resource}/{id}", s.getExtras)
	s.mux.HandleFunc("PUT /api/extras/{resource}/{id}", s.putExtras)
}

func (s *Server) hListItems(w http.ResponseWriter, r *http.Request) {
	items, _ := s.store.ListItems(r.URL.Query().Get("category"), r.URL.Query().Get("q"))
	if items == nil {
		items = []store.Item{}
	}
	j(w, 200, items)
}

func (s *Server) hCreateItem(w http.ResponseWriter, r *http.Request) {
	if LimitReached(s.limits.MaxItems, s.store.ItemCount()) {
		j(w, 402, map[string]string{"error": fmt.Sprintf("Free tier limit: %d items", s.limits.MaxItems)})
		return
	}
	var body struct {
		Name     string `json:"name"`
		Category string `json:"category"`
		Notes    string `json:"notes"`
	}
	json.NewDecoder(r.Body).Decode(&body)
	if body.Name == "" {
		j(w, 400, map[string]string{"error": "name required"})
		return
	}
	id, _ := s.store.CreateItem(body.Name, body.Category, body.Notes)
	j(w, 201, map[string]any{"id": id, "name": body.Name})
}

func (s *Server) hDeleteItem(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	s.store.DeleteItem(id)
	j(w, 200, map[string]string{"status": "deleted"})
}

func (s *Server) hCheckOut(w http.ResponseWriter, r *http.Request) {
	if LimitReached(s.limits.MaxLoans, s.store.LoanCount()) {
		j(w, 402, map[string]string{"error": fmt.Sprintf("Free tier limit: %d active loans", s.limits.MaxLoans)})
		return
	}
	var body struct {
		ItemID   int64  `json:"item_id"`
		Borrower string `json:"borrower_name"`
		Email    string `json:"borrower_email"`
		DueDate  string `json:"due_date"`
		Notes    string `json:"notes"`
	}
	json.NewDecoder(r.Body).Decode(&body)
	if body.ItemID == 0 || body.Borrower == "" {
		j(w, 400, map[string]string{"error": "item_id and borrower_name required"})
		return
	}
	id, err := s.store.CheckOut(body.ItemID, body.Borrower, body.Email, body.DueDate, body.Notes)
	if err != nil {
		j(w, 409, map[string]string{"error": err.Error()})
		return
	}
	j(w, 201, map[string]any{"loan_id": id})
}

func (s *Server) hCheckIn(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	s.store.CheckIn(id)
	j(w, 200, map[string]string{"status": "returned"})
}

func (s *Server) hListLoans(w http.ResponseWriter, r *http.Request) {
	active := r.URL.Query().Get("active") != "false"
	loans, _ := s.store.ListLoans(active)
	if loans == nil {
		loans = []store.Loan{}
	}
	j(w, 200, loans)
}

func (s *Server) hStats(w http.ResponseWriter, r *http.Request) { j(w, 200, s.store.GetStats()) }

func j(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func (s *Server) hUI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write([]byte(uiHTML))
}

const uiHTML = `<!DOCTYPE html><html lang="en"><head><meta charset="UTF-8"><meta name="viewport" content="width=device-width,initial-scale=1.0"><title>Checkout — Stockyard</title>
<style>*{margin:0;padding:0;box-sizing:border-box}:root{--bg:#1a1410;--bg2:#241e18;--bg3:#2e261e;--rust:#c45d2c;--rust-light:#e8753a;--leather:#a0845c;--cream:#f0e6d3;--cream-dim:#bfb5a3;--gold:#d4a843;--green:#4a8c5c;--red:#c44a2c;--font:'JetBrains Mono',monospace}body{background:var(--bg);color:var(--cream);font-family:var(--font);font-size:0.82rem}.header{padding:1rem 1.5rem;border-bottom:1px solid var(--bg3);display:flex;justify-content:space-between;align-items:center}.header h1{font-size:0.9rem;color:var(--rust-light);letter-spacing:2px;text-transform:uppercase}.main{padding:1.5rem}.stat-grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(120px,1fr));gap:1rem;margin-bottom:1.5rem}.stat{background:var(--bg2);border:1px solid var(--bg3);padding:1rem;text-align:center}.stat-val{font-size:1.5rem;color:var(--cream)}.stat-label{font-size:0.65rem;color:var(--leather);text-transform:uppercase;letter-spacing:1px}input,select{background:var(--bg2);border:1px solid var(--bg3);color:var(--cream);padding:0.5rem;font-family:var(--font);font-size:0.8rem;width:100%}button{background:var(--rust);color:var(--cream);border:none;padding:0.5rem 1rem;cursor:pointer;font-family:var(--font);font-size:0.75rem}button:hover{background:var(--rust-light)}.btn-sm{padding:0.3rem 0.6rem;font-size:0.7rem}.btn-green{background:var(--green)}.btn-green:hover{background:#5aa06c}table{width:100%;border-collapse:collapse}th{text-align:left;padding:0.5rem;color:var(--leather);font-size:0.7rem;text-transform:uppercase;border-bottom:1px solid var(--bg3)}td{padding:0.5rem;border-bottom:1px solid var(--bg3);color:var(--cream-dim)}.badge{display:inline-block;padding:0.15rem 0.5rem;font-size:0.65rem}.badge-green{background:#1a3a24;color:#6fcf97}.badge-red{background:#3a1a1a;color:#cf6f6f}.badge-gold{background:#3a3418;color:var(--gold)}.form-row{margin-bottom:0.6rem}.form-row label{display:block;color:var(--leather);font-size:0.65rem;text-transform:uppercase;margin-bottom:0.2rem}.tabs{display:flex;border-bottom:1px solid var(--bg3)}.tab{padding:0.7rem 1.5rem;cursor:pointer;color:var(--cream-dim);border-bottom:2px solid transparent}.tab:hover{color:var(--cream)}.tab.active{color:var(--rust-light);border-bottom-color:var(--rust)}.panel{display:none;padding:1.5rem}.panel.active{display:block}.empty{text-align:center;padding:2rem;color:var(--leather)}</style></head>
<body><div class="header"><h1>Checkout</h1><span style="color:var(--leather);font-size:0.7rem">Stockyard</span></div>
<div class="tabs"><div class="tab active" onclick="showTab('overview')">Overview</div><div class="tab" onclick="showTab('items')">Items</div><div class="tab" onclick="showTab('loans')">Loan History</div></div>
<div id="overview" class="panel active"><div class="stat-grid" id="stats"></div><h3 style="color:var(--leather);font-size:0.7rem;text-transform:uppercase;letter-spacing:1px;margin-bottom:0.8rem">Active Loans</h3><div id="activeLoans"></div></div>
<div id="items" class="panel"><button onclick="showAddItem()" style="margin-bottom:1rem">+ Add Item</button><div id="addItemForm" style="display:none;background:var(--bg2);border:1px solid var(--bg3);padding:1rem;margin-bottom:1rem"><div class="form-row"><label>Name</label><input id="iName"></div><div class="form-row"><label>Category</label><input id="iCat"></div><button onclick="createItem()">Save</button> <button onclick="document.getElementById('addItemForm').style.display='none'" style="background:var(--bg3)">Cancel</button></div><table id="itemTable"><tr><th>Item</th><th>Category</th><th>Status</th><th></th></tr></table></div>
<div id="loans" class="panel"><div id="loanHistory"></div></div>
<div id="checkoutModal" style="display:none;position:fixed;inset:0;background:rgba(0,0,0,0.7);z-index:100;display:none;align-items:center;justify-content:center"><div style="background:var(--bg2);border:1px solid var(--bg3);padding:1.5rem;max-width:400px;width:90%"><h3 style="color:var(--rust-light);margin-bottom:1rem;font-size:0.8rem">Check Out Item</h3><div class="form-row"><label>Borrower Name *</label><input id="coName"></div><div class="form-row"><label>Email</label><input id="coEmail"></div><div class="form-row"><label>Due Date</label><input id="coDue" type="date"></div><button onclick="doCheckout()">Check Out</button> <button onclick="hideModal()" style="background:var(--bg3)">Cancel</button></div></div>
<script>
let checkoutItemId=0;
function showTab(t){document.querySelectorAll('.tab').forEach(e=>e.classList.remove('active'));document.querySelectorAll('.panel').forEach(e=>e.classList.remove('active'));document.getElementById(t).classList.add('active');document.querySelectorAll('.tab').forEach(e=>{if(e.textContent.toLowerCase().replace(' ','')===t)e.classList.add('active')});load()}
async function load(){
const s=await(await fetch('/api/stats')).json();document.getElementById('stats').innerHTML='<div class="stat"><div class="stat-val">'+s.total_items+'</div><div class="stat-label">Items</div></div><div class="stat"><div class="stat-val">'+s.checked_out+'</div><div class="stat-label">Checked Out</div></div><div class="stat"><div class="stat-val">'+s.available+'</div><div class="stat-label">Available</div></div><div class="stat"><div class="stat-val" style="color:'+(s.overdue>0?'var(--red)':'var(--cream)')+'">'+s.overdue+'</div><div class="stat-label">Overdue</div></div>';
const loans=await(await fetch('/api/loans?active=true')).json();if(loans.length===0){document.getElementById('activeLoans').innerHTML='<div class="empty">No active loans</div>'}else{let h='<table><tr><th>Item</th><th>Borrower</th><th>Due</th><th>Status</th><th></th></tr>';loans.forEach(l=>{const badge=l.overdue?'badge-red':'badge-green';const label=l.overdue?'overdue':'out';h+='<tr><td>'+l.item_name+'</td><td>'+l.borrower_name+'</td><td>'+(l.due_date||'—')+'</td><td><span class="badge '+badge+'">'+label+'</span></td><td><button class="btn-sm btn-green" onclick="checkin('+l.id+')">Return</button></td></tr>'});h+='</table>';document.getElementById('activeLoans').innerHTML=h}
const items=await(await fetch('/api/items')).json();let it='<tr><th>Item</th><th>Category</th><th>Status</th><th></th></tr>';items.forEach(i=>{const badge=i.status==='available'?'badge-green':'badge-gold';it+='<tr><td>'+i.name+'</td><td>'+(i.category||'—')+'</td><td><span class="badge '+badge+'">'+i.status+'</span></td><td>'+(i.status==='available'?'<button class="btn-sm" onclick="showCheckout('+i.id+')">Check Out</button>':'')+'</td></tr>'});document.getElementById('itemTable').innerHTML=it;
const all=await(await fetch('/api/loans?active=false')).json();if(all.length===0){document.getElementById('loanHistory').innerHTML='<div class="empty">No loans yet</div>'}else{let h='<table><tr><th>Item</th><th>Borrower</th><th>Out</th><th>Due</th><th>Returned</th></tr>';all.forEach(l=>{h+='<tr><td>'+l.item_name+'</td><td>'+l.borrower_name+'</td><td>'+l.checked_out.split(' ')[0]+'</td><td>'+(l.due_date||'—')+'</td><td>'+(l.returned_at?l.returned_at.split(' ')[0]:'<span class="badge badge-gold">out</span>')+'</td></tr>'});h+='</table>';document.getElementById('loanHistory').innerHTML=h}}
function showAddItem(){document.getElementById('addItemForm').style.display='block'}
async function createItem(){const n=document.getElementById('iName').value;if(!n)return;await fetch('/api/items',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({name:n,category:document.getElementById('iCat').value})});document.getElementById('addItemForm').style.display='none';document.getElementById('iName').value='';load()}
function showCheckout(id){checkoutItemId=id;document.getElementById('checkoutModal').style.display='flex'}
function hideModal(){document.getElementById('checkoutModal').style.display='none'}
async function doCheckout(){const n=document.getElementById('coName').value;if(!n){alert('Name required');return}await fetch('/api/checkout',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({item_id:checkoutItemId,borrower_name:n,borrower_email:document.getElementById('coEmail').value,due_date:document.getElementById('coDue').value})});hideModal();load()}
async function checkin(id){await fetch('/api/checkin/'+id,{method:'POST'});load()}
load();</script></body></html>`

// ─── personalization (auto-added) ──────────────────────────────────

func (s *Server) loadPersonalConfig() {
	path := filepath.Join(s.dataDir, "config.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var cfg map[string]json.RawMessage
	if err := json.Unmarshal(data, &cfg); err != nil {
		log.Printf("checkout: warning: could not parse config.json: %v", err)
		return
	}
	s.pCfg = cfg
	log.Printf("checkout: loaded personalization from %s", path)
}

func (s *Server) configHandler(w http.ResponseWriter, r *http.Request) {
	if s.pCfg == nil {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte("{}"))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(s.pCfg)
}

func (s *Server) listExtras(w http.ResponseWriter, r *http.Request) {
	resource := r.PathValue("resource")
	all := s.store.AllExtras(resource)
	out := make(map[string]json.RawMessage, len(all))
	for id, data := range all {
		out[id] = json.RawMessage(data)
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(out)
}

func (s *Server) getExtras(w http.ResponseWriter, r *http.Request) {
	resource := r.PathValue("resource")
	id := r.PathValue("id")
	data := s.store.GetExtras(resource, id)
	w.Header().Set("Content-Type", "application/json")
	w.Write([]byte(data))
}

func (s *Server) putExtras(w http.ResponseWriter, r *http.Request) {
	resource := r.PathValue("resource")
	id := r.PathValue("id")
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, `{"error":"read body"}`, 400)
		return
	}
	var probe map[string]any
	if err := json.Unmarshal(body, &probe); err != nil {
		http.Error(w, `{"error":"invalid json"}`, 400)
		return
	}
	if err := s.store.SetExtras(resource, id, string(body)); err != nil {
		http.Error(w, `{"error":"save failed"}`, 500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write([]byte(`{"ok":"saved"}`))
}

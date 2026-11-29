package control

import (
	"context"
	"fmt"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func (s *Server) platformAdminRole(ctx context.Context, userID int64, username string) string {
	if username != "" && username == s.adminUsername {
		return "owner"
	}
	var role string
	if err := s.db.conn.QueryRowContext(ctx, `SELECT role FROM platform_admins WHERE user_id=?`, userID).Scan(&role); err != nil {
		return ""
	}
	return role
}

func (s *Server) isPlatformAdmin(ctx context.Context, userID int64, username string) bool {
	return s.platformAdminRole(ctx, userID, username) != ""
}

type adminStatusWriter struct {
	http.ResponseWriter
	status int
}

func (w *adminStatusWriter) WriteHeader(status int) {
	if w.status != 0 { return }
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *adminStatusWriter) Write(data []byte) (int, error) {
	if w.status == 0 { w.WriteHeader(http.StatusOK) }
	return w.ResponseWriter.Write(data)
}

func (w *adminStatusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *adminStatusWriter) Flush() {
	if w.status == 0 { w.WriteHeader(http.StatusOK) }
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok { flusher.Flush() }
}

func platformAdminRequestAllowed(role, method string) bool {
	return role != "auditor" || method == http.MethodGet || method == http.MethodHead
}

func platformAdminAuditOutcome(status int) string {
	if status == http.StatusForbidden || status == http.StatusUnauthorized { return "denied" }
	if status >= 400 { return "failure" }
	return "success"
}

func (s *Server) recordPlatformAdminAudit(r *http.Request, user *sharedAdminActor, status int) {
	if user == nil || s.db == nil { return }
	if status == 0 { status = http.StatusOK }
	outcome := platformAdminAuditOutcome(status)
	path := r.URL.Path
	if len(path) > 255 { path = path[:255] }
	action := r.Method + " " + path
	if len(action) > 160 { action = action[:160] }
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	_, _ = s.db.conn.ExecContext(ctx, `
		INSERT INTO platform_admin_audit(actor_user_id,actor_role,action,method,path,outcome,status_code,ip,request_id)
		VALUES(?,?,?,?,?,?,?,?,?)`,
		user.id, user.role, action, r.Method, path, outcome, status, clientIP(r), systemRequestIDFromContext(r.Context()))
}

type sharedAdminActor struct {
	id int64
	role string
}

func (srv *Server) RequireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return srv.RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		user := UserFromContext(r.Context())
		if user == nil {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		role := srv.platformAdminRole(r.Context(), user.ID, user.Username)
		if role == "" {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		actor := &sharedAdminActor{id:user.ID, role:role}
		if !platformAdminRequestAllowed(role, r.Method) {
			w.WriteHeader(http.StatusForbidden)
			srv.recordPlatformAdminAudit(r, actor, http.StatusForbidden)
			return
		}
		recorder := &adminStatusWriter{ResponseWriter:w}
		next(recorder, r)
		if (r.Method != http.MethodGet && r.Method != http.MethodHead) || r.URL.Path == "/admin/api/users/export.csv" {
			srv.recordPlatformAdminAudit(r, actor, recorder.status)
		}
	})
}

func (s *Server) handleAdminAudit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet { http.Error(w, "method not allowed", http.StatusMethodNotAllowed); return }
	limit := 200
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 500 { http.Error(w, "limit must be between 1 and 500", http.StatusBadRequest); return }
		limit = n
	}
	rows, err := s.db.conn.QueryContext(r.Context(), `
		SELECT a.id,a.actor_user_id,COALESCE(u.username,''),a.actor_role,a.action,a.method,a.path,
		       a.outcome,a.status_code,a.ip,a.request_id,a.created_at
		FROM platform_admin_audit a LEFT JOIN users u ON u.id=a.actor_user_id
		ORDER BY a.id DESC LIMIT ?`, limit)
	if err != nil { apiError(w, fmt.Errorf("could not load administrator audit: %w", err)); return }
	defer rows.Close()
	out := make([]map[string]interface{},0,limit)
	for rows.Next() {
		var id int64
		var actorID *int64
		var username, role, action, method, path, outcome, ip, requestID string
		var status int
		var created time.Time
		if err := rows.Scan(&id,&actorID,&username,&role,&action,&method,&path,&outcome,&status,&ip,&requestID,&created); err != nil {
			apiError(w, fmt.Errorf("could not read administrator audit: %w", err)); return
		}
		out=append(out,map[string]interface{}{"id":id,"actor_user_id":actorID,"username":username,"role":role,"action":action,"method":method,"path":path,"outcome":outcome,"status_code":status,"ip":ip,"request_id":requestID,"created_at":created})
	}
	if err := rows.Err(); err != nil { apiError(w, err); return }
	writeJSON(w,http.StatusOK,map[string]interface{}{"ok":true,"events":out})
}

func (s *Server) handleAdminHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet { http.Error(w, "method not allowed", http.StatusMethodNotAllowed); return }
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	dbStatus := "ok"
	if err := s.db.Ping(ctx); err != nil { dbStatus = "error" }
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	health := map[string]interface{}{
		"status":"ok",
		"database":dbStatus,
		"uptime_seconds":int64(time.Since(s.startedAt).Seconds()),
		"goroutines":runtime.NumGoroutine(),
		"memory_alloc_bytes":mem.Alloc,
		"memory_sys_bytes":mem.Sys,
		"connected_agents":len(s.hub.List()),
		"checked_at":time.Now().UTC(),
	}
	if dbStatus != "ok" { health["status"]="degraded" }
	var disk syscall.Statfs_t
	if err := syscall.Statfs(s.cfg.DataRoot,&disk); err == nil {
		health["disk_total_bytes"]=disk.Blocks*uint64(disk.Bsize)
		health["disk_available_bytes"]=disk.Bavail*uint64(disk.Bsize)
	} else {
		health["disk_status"]="unavailable"
		health["status"]="degraded"
	}
	writeJSON(w,http.StatusOK,map[string]interface{}{"ok":true,"health":health})
}

func (s *Server) handlePlatformAdmins(w http.ResponseWriter, r *http.Request) {
	actor := UserFromContext(r.Context())
	if actor == nil || s.platformAdminRole(r.Context(),actor.ID,actor.Username)!="owner" {
		http.Error(w,"Forbidden",http.StatusForbidden); return
	}
	switch r.Method {
	case http.MethodGet:
		rows,err:=s.db.conn.QueryContext(r.Context(),`
			SELECT pa.user_id,u.username,u.email,pa.role,pa.created_at
			FROM platform_admins pa JOIN users u ON u.id=pa.user_id
			ORDER BY FIELD(pa.role,'owner','admin','auditor'),pa.created_at`)
		if err!=nil { apiError(w,fmt.Errorf("could not list platform administrators: %w",err));return }
		defer rows.Close()
		items:=make([]map[string]interface{},0)
		for rows.Next(){
			var id int64;var username,email,role string;var created time.Time
			if err:=rows.Scan(&id,&username,&email,&role,&created);err!=nil{apiError(w,err);return}
			items=append(items,map[string]interface{}{"user_id":id,"username":username,"email":email,"role":role,"created_at":created})
		}
		if err:=rows.Err();err!=nil{apiError(w,err);return}
		writeJSON(w,http.StatusOK,map[string]interface{}{"ok":true,"admins":items,"can_manage":true})
	case http.MethodPost:
		var in struct { UserID int64 `json:"user_id"`; Role string `json:"role"` }
		if err:=decodeJSON(r,&in);err!=nil{apiError(w,fmt.Errorf("invalid administrator request"));return}
		in.Role=strings.ToLower(strings.TrimSpace(in.Role))
		if in.UserID<1 || (in.Role!="admin" && in.Role!="auditor"){http.Error(w,"user_id and role admin/auditor are required",http.StatusBadRequest);return}
		if in.UserID==actor.ID{http.Error(w,"owner role cannot be changed",http.StatusConflict);return}
		var targetUsername string
		if err:=s.db.conn.QueryRowContext(r.Context(),`SELECT username FROM users WHERE id=?`,in.UserID).Scan(&targetUsername);err!=nil{http.NotFound(w,r);return}
		if targetUsername==s.adminUsername { http.Error(w,"primary owner role cannot be changed",http.StatusConflict);return }
		var existingRole string
		roleErr:=s.db.conn.QueryRowContext(r.Context(),`SELECT role FROM platform_admins WHERE user_id=?`,in.UserID).Scan(&existingRole)
		if roleErr==nil && existingRole=="owner" { http.Error(w,"owner role cannot be changed",http.StatusConflict);return }
		_,err:=s.db.conn.ExecContext(r.Context(),`
			INSERT INTO platform_admins(user_id,role,created_by)
			VALUES(?,?,?)
			ON DUPLICATE KEY UPDATE role=VALUES(role),created_by=VALUES(created_by)`,in.UserID,in.Role,actor.ID)
		if err!=nil{apiError(w,fmt.Errorf("could not assign platform role: %w",err));return}
		writeJSON(w,http.StatusOK,map[string]interface{}{"ok":true})
	default:
		http.Error(w,"method not allowed",http.StatusMethodNotAllowed)
	}
}

func (s *Server) handlePlatformAdminByID(w http.ResponseWriter, r *http.Request) {
	if r.Method!=http.MethodDelete{http.Error(w,"method not allowed",http.StatusMethodNotAllowed);return}
	actor:=UserFromContext(r.Context())
	if actor==nil || s.platformAdminRole(r.Context(),actor.ID,actor.Username)!="owner"{http.Error(w,"Forbidden",http.StatusForbidden);return}
	id,err:=strconv.ParseInt(strings.TrimPrefix(r.URL.Path,"/admin/api/platform-admins/"),10,64)
	if err!=nil || id<1{http.Error(w,"invalid administrator id",http.StatusBadRequest);return}
	var username string
	if err:=s.db.conn.QueryRowContext(r.Context(),`SELECT username FROM users WHERE id=?`,id).Scan(&username);err!=nil{http.NotFound(w,r);return}
	if username==s.adminUsername || id==actor.ID{http.Error(w,"the primary owner cannot be removed",http.StatusConflict);return}
	if _,err:=s.db.conn.ExecContext(r.Context(),`DELETE FROM platform_admins WHERE user_id=? AND role<>'owner'`,id);err!=nil{apiError(w,err);return}
	writeJSON(w,http.StatusOK,map[string]interface{}{"ok":true})
}

func (db *DB) ExecPrimaryAdminSeed(ctx context.Context, username string) error {
	if strings.TrimSpace(username)=="" { return nil }
	_,err:=db.conn.ExecContext(ctx,`
		INSERT INTO platform_admins(user_id,role)
		SELECT id,'owner' FROM users WHERE username=?
		ON DUPLICATE KEY UPDATE role='owner'`,username)
	return err
}

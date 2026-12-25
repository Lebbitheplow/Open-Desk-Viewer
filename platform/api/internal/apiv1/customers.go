package apiv1

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/OpenDeskViewer/platform/api/internal/audit"
	"github.com/OpenDeskViewer/platform/api/internal/httpx"
	"github.com/google/uuid"
)

// Customer is an organisation whose devices this deployment manages.
type Customer struct {
	ID          uuid.UUID `json:"id"`
	Code        string    `json:"code"`
	Name        string    `json:"name"`
	ExternalID  *string   `json:"external_id,omitempty"`
	Description *string   `json:"description,omitempty"`
	// The contact fields are what a technician searches by when somebody rings.
	ContactName  *string   `json:"contact_name,omitempty"`
	ContactEmail *string   `json:"contact_email,omitempty"`
	ContactPhone *string   `json:"contact_phone,omitempty"`
	Address      *string   `json:"address,omitempty"`
	DeviceCount  int64     `json:"device_count"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// customerColumns is the select list every customer query shares.
const customerColumns = `
	c.id, c.code, c.name, c.external_id, c.description,
	c.contact_name, c.contact_email, c.contact_phone, c.address,
	c.created_at, c.updated_at,
	(SELECT COUNT(*) FROM devices d WHERE d.customer_id = c.id)`

func scanCustomer(row interface{ Scan(...any) error }) (Customer, error) {
	var c Customer
	err := row.Scan(&c.ID, &c.Code, &c.Name, &c.ExternalID, &c.Description,
		&c.ContactName, &c.ContactEmail, &c.ContactPhone, &c.Address,
		&c.CreatedAt, &c.UpdatedAt, &c.DeviceCount)
	return c, err
}

// customerFields is the body of a create or an update. A pointer that is nil
// was not sent; one that is empty clears the column.
type customerFields struct {
	Code         *string `json:"code"`
	Name         *string `json:"name"`
	ExternalID   *string `json:"external_id"`
	Description  *string `json:"description"`
	ContactName  *string `json:"contact_name"`
	ContactEmail *string `json:"contact_email"`
	ContactPhone *string `json:"contact_phone"`
	Address      *string `json:"address"`
}

// clean trims and bounds every field that was sent.
func (f *customerFields) clean() error {
	for _, field := range []struct {
		name  string
		value *string
		limit int
	}{
		{"code", f.Code, 100}, {"name", f.Name, 255},
		{"external_id", f.ExternalID, 255}, {"description", f.Description, 4000},
		{"contact_name", f.ContactName, 255}, {"contact_email", f.ContactEmail, 255},
		{"contact_phone", f.ContactPhone, 64}, {"address", f.Address, 1000},
	} {
		if field.value == nil {
			continue
		}
		cleaned, err := cleanText(field.name, *field.value, field.limit)
		if err != nil {
			return err
		}
		*field.value = cleaned
	}
	if (f.Code != nil && *f.Code == "") || (f.Name != nil && *f.Name == "") {
		return errors.New("code and name may not be empty")
	}
	if f.ContactEmail != nil && *f.ContactEmail != "" && !plausibleEmail(*f.ContactEmail) {
		return errors.New("contact_email is not a valid email address")
	}
	return nil
}

// Location is a site belonging to a customer.
type Location struct {
	ID         uuid.UUID `json:"id"`
	CustomerID uuid.UUID `json:"customer_id"`
	Name       string    `json:"name"`
	ExternalID *string   `json:"external_id,omitempty"`
	Address    *string   `json:"address,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// HandleCustomers serves GET /api/v1/customers.
func (h *Handler) HandleCustomers(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.viewer(w, r); !ok {
		return
	}

	p := parsePage(r)

	var conditions []string
	var args []any
	for _, term := range searchTerms(r.URL.Query().Get("q")) {
		args = append(args, term.pattern)
		clause := customerSearchClause(len(args))
		if term.digits != "" {
			args = append(args, term.digits)
			clause = "(" + clause + " OR " + phoneSearchClause(len(args)) + ")"
		}
		conditions = append(conditions, clause)
	}
	where := ""
	if len(conditions) > 0 {
		where = " WHERE " + strings.Join(conditions, " AND ")
	}

	var total int64
	if err := h.db.QueryRow(r.Context(), `SELECT COUNT(*) FROM customers c`+where, args...).Scan(&total); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to count customers")
		return
	}

	args = append(args, p.PageSize, p.Offset)
	rows, err := h.db.Query(r.Context(), `SELECT `+customerColumns+` FROM customers c`+where+
		fmt.Sprintf(" ORDER BY c.name, c.id LIMIT $%d OFFSET $%d", len(args)-1, len(args)), args...)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to list customers")
		return
	}
	defer rows.Close()

	customers := make([]Customer, 0)
	for rows.Next() {
		c, err := scanCustomer(rows)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "failed to read customer")
			return
		}
		customers = append(customers, c)
	}
	if rows.Err() != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to read customers")
		return
	}

	writePage(w, p, total, customers)
}

// HandleCustomerDetail serves GET /api/v1/customers/{id}.
func (h *Handler) HandleCustomerDetail(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.viewer(w, r); !ok {
		return
	}
	customerID, ok := pathUUID(w, r, "id")
	if !ok {
		return
	}

	c, err := scanCustomer(h.db.QueryRow(r.Context(),
		`SELECT `+customerColumns+` FROM customers c WHERE c.id = $1`, customerID))
	if err != nil {
		dbError(w, err, "failed to read customer")
		return
	}

	httpx.WriteJSON(w, http.StatusOK, c)
}

// HandleCreateCustomer serves POST /api/v1/customers.
func (h *Handler) HandleCreateCustomer(w http.ResponseWriter, r *http.Request) {
	user, ok := h.admin(w, r)
	if !ok {
		return
	}

	var req customerFields
	if !decodeBody(w, r, &req) {
		return
	}
	if req.Code == nil || req.Name == nil {
		writeJSONError(w, http.StatusBadRequest, "code and name are required")
		return
	}
	if err := req.clean(); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	c, err := scanCustomer(h.db.QueryRow(r.Context(), `
		INSERT INTO customers AS c (code, name, external_id, description,
		                            contact_name, contact_email, contact_phone, address)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		RETURNING `+customerColumns,
		req.Code, req.Name, derefOrNil(req.ExternalID), derefOrNil(req.Description),
		derefOrNil(req.ContactName), derefOrNil(req.ContactEmail),
		derefOrNil(req.ContactPhone), derefOrNil(req.Address)))
	if err != nil {
		dbError(w, err, "failed to create customer")
		return
	}

	h.record(r.Context(), audit.Event{
		Type:        "customer.created",
		ActorID:     user.ID,
		Resource:    "customer",
		ResourceID:  c.ID.String(),
		CustomerID:  &c.ID,
		Description: "Customer created: " + c.Name,
		Metadata:    map[string]any{"code": c.Code, "name": c.Name},
	})

	httpx.WriteJSON(w, http.StatusCreated, c)
}

// HandleUpdateCustomer serves PATCH /api/v1/customers/{id}.
func (h *Handler) HandleUpdateCustomer(w http.ResponseWriter, r *http.Request) {
	user, ok := h.admin(w, r)
	if !ok {
		return
	}
	customerID, ok := pathUUID(w, r, "id")
	if !ok {
		return
	}

	var req customerFields
	if !decodeBody(w, r, &req) {
		return
	}
	if err := req.clean(); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	c, err := scanCustomer(h.db.QueryRow(r.Context(), `
		UPDATE customers AS c
		SET code          = COALESCE($2, code),
		    name          = COALESCE($3, name),
		    external_id   = CASE WHEN $4::boolean THEN $5 ELSE external_id END,
		    description   = CASE WHEN $6::boolean THEN $7 ELSE description END,
		    contact_name  = CASE WHEN $8::boolean THEN $9 ELSE contact_name END,
		    contact_email = CASE WHEN $10::boolean THEN $11 ELSE contact_email END,
		    contact_phone = CASE WHEN $12::boolean THEN $13 ELSE contact_phone END,
		    address       = CASE WHEN $14::boolean THEN $15 ELSE address END,
		    updated_at    = now()
		WHERE id = $1
		RETURNING `+customerColumns,
		customerID, req.Code, req.Name,
		req.ExternalID != nil, derefOrNil(req.ExternalID),
		req.Description != nil, derefOrNil(req.Description),
		req.ContactName != nil, derefOrNil(req.ContactName),
		req.ContactEmail != nil, derefOrNil(req.ContactEmail),
		req.ContactPhone != nil, derefOrNil(req.ContactPhone),
		req.Address != nil, derefOrNil(req.Address)))
	if err != nil {
		dbError(w, err, "failed to update customer")
		return
	}

	h.record(r.Context(), audit.Event{
		Type:        "customer.updated",
		ActorID:     user.ID,
		Resource:    "customer",
		ResourceID:  c.ID.String(),
		CustomerID:  &c.ID,
		Description: "Customer updated: " + c.Name,
	})

	httpx.WriteJSON(w, http.StatusOK, c)
}

// derefOrNil turns a *string that means "set to this" into the value, and an
// absent one into nil, so a nullable column can be cleared by sending "".
func derefOrNil(s *string) *string {
	if s == nil {
		return nil
	}
	return nullableString(*s)
}

// HandleDeleteCustomer serves DELETE /api/v1/customers/{id}.
//
// Devices reference customers with ON DELETE SET NULL, so deleting a customer
// orphans its devices rather than removing them. That is the right trade: a
// device that still exists on someone's desk should not vanish from the fleet
// because a customer record was tidied up.
func (h *Handler) HandleDeleteCustomer(w http.ResponseWriter, r *http.Request) {
	user, ok := h.admin(w, r)
	if !ok {
		return
	}
	customerID, ok := pathUUID(w, r, "id")
	if !ok {
		return
	}

	var name string
	if err := h.db.QueryRow(r.Context(), `SELECT name FROM customers WHERE id = $1`, customerID).Scan(&name); err != nil {
		dbError(w, err, "failed to read customer")
		return
	}

	if _, err := h.db.Exec(r.Context(), `DELETE FROM customers WHERE id = $1`, customerID); err != nil {
		dbError(w, err, "failed to delete customer")
		return
	}

	h.record(r.Context(), audit.Event{
		Type:        "customer.deleted",
		ActorID:     user.ID,
		Resource:    "customer",
		ResourceID:  customerID.String(),
		Description: "Customer deleted: " + name,
		Metadata:    map[string]any{"name": name},
	})

	httpx.WriteJSON(w, http.StatusOK, map[string]any{"success": true})
}

// HandleLocations serves GET /api/v1/customers/{id}/locations.
func (h *Handler) HandleLocations(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.viewer(w, r); !ok {
		return
	}
	customerID, ok := pathUUID(w, r, "id")
	if !ok {
		return
	}

	p := parsePage(r)

	var total int64
	if err := h.db.QueryRow(r.Context(),
		`SELECT COUNT(*) FROM locations WHERE customer_id = $1`, customerID).Scan(&total); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to count locations")
		return
	}

	rows, err := h.db.Query(r.Context(), `
		SELECT id, customer_id, name, external_id, address, created_at, updated_at
		FROM locations WHERE customer_id = $1
		ORDER BY name
		LIMIT $2 OFFSET $3`, customerID, p.PageSize, p.Offset)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to list locations")
		return
	}
	defer rows.Close()

	locations := make([]Location, 0)
	for rows.Next() {
		var l Location
		if err := rows.Scan(&l.ID, &l.CustomerID, &l.Name, &l.ExternalID, &l.Address,
			&l.CreatedAt, &l.UpdatedAt); err != nil {
			writeJSONError(w, http.StatusInternalServerError, "failed to read location")
			return
		}
		locations = append(locations, l)
	}
	if rows.Err() != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to read locations")
		return
	}

	writePage(w, p, total, locations)
}

// HandleCreateLocation serves POST /api/v1/customers/{id}/locations.
func (h *Handler) HandleCreateLocation(w http.ResponseWriter, r *http.Request) {
	user, ok := h.admin(w, r)
	if !ok {
		return
	}
	customerID, ok := pathUUID(w, r, "id")
	if !ok {
		return
	}

	var req struct {
		Name       string `json:"name"`
		ExternalID string `json:"external_id"`
		Address    string `json:"address"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Name) == "" {
		writeJSONError(w, http.StatusBadRequest, "name is required")
		return
	}

	var l Location
	err := h.db.QueryRow(r.Context(), `
		INSERT INTO locations (customer_id, name, external_id, address)
		VALUES ($1, $2, $3, $4)
		RETURNING id, customer_id, name, external_id, address, created_at, updated_at`,
		customerID, strings.TrimSpace(req.Name), nullableString(req.ExternalID), nullableString(req.Address)).
		Scan(&l.ID, &l.CustomerID, &l.Name, &l.ExternalID, &l.Address, &l.CreatedAt, &l.UpdatedAt)
	if err != nil {
		dbError(w, err, "failed to create location")
		return
	}

	h.record(r.Context(), audit.Event{
		Type:        "location.created",
		ActorID:     user.ID,
		Resource:    "location",
		ResourceID:  l.ID.String(),
		CustomerID:  &customerID,
		Description: "Location created: " + l.Name,
	})

	httpx.WriteJSON(w, http.StatusCreated, l)
}

// HandleUpdateLocation serves PATCH /api/v1/customers/{id}/locations/{locationId}.
func (h *Handler) HandleUpdateLocation(w http.ResponseWriter, r *http.Request) {
	user, ok := h.admin(w, r)
	if !ok {
		return
	}
	customerID, ok := pathUUID(w, r, "id")
	if !ok {
		return
	}
	locationID, ok := pathUUID(w, r, "locationId")
	if !ok {
		return
	}

	var req struct {
		Name       *string `json:"name"`
		ExternalID *string `json:"external_id"`
		Address    *string `json:"address"`
	}
	if !decodeBody(w, r, &req) {
		return
	}

	// Matching on customer_id as well as id means a location cannot be edited
	// through the wrong customer's URL.
	var l Location
	err := h.db.QueryRow(r.Context(), `
		UPDATE locations
		SET name        = COALESCE($3, name),
		    external_id = CASE WHEN $4::boolean THEN $5 ELSE external_id END,
		    address     = CASE WHEN $6::boolean THEN $7 ELSE address END,
		    updated_at  = now()
		WHERE id = $1 AND customer_id = $2
		RETURNING id, customer_id, name, external_id, address, created_at, updated_at`,
		locationID, customerID, req.Name,
		req.ExternalID != nil, derefOrNil(req.ExternalID),
		req.Address != nil, derefOrNil(req.Address)).
		Scan(&l.ID, &l.CustomerID, &l.Name, &l.ExternalID, &l.Address, &l.CreatedAt, &l.UpdatedAt)
	if err != nil {
		dbError(w, err, "failed to update location")
		return
	}

	h.record(r.Context(), audit.Event{
		Type:        "location.updated",
		ActorID:     user.ID,
		Resource:    "location",
		ResourceID:  l.ID.String(),
		CustomerID:  &customerID,
		Description: "Location updated: " + l.Name,
	})

	httpx.WriteJSON(w, http.StatusOK, l)
}

// HandleDeleteLocation serves DELETE /api/v1/customers/{id}/locations/{locationId}.
func (h *Handler) HandleDeleteLocation(w http.ResponseWriter, r *http.Request) {
	user, ok := h.admin(w, r)
	if !ok {
		return
	}
	customerID, ok := pathUUID(w, r, "id")
	if !ok {
		return
	}
	locationID, ok := pathUUID(w, r, "locationId")
	if !ok {
		return
	}

	tag, err := h.db.Exec(r.Context(),
		`DELETE FROM locations WHERE id = $1 AND customer_id = $2`, locationID, customerID)
	if err != nil {
		dbError(w, err, "failed to delete location")
		return
	}
	if tag.RowsAffected() == 0 {
		writeJSONError(w, http.StatusNotFound, "location not found")
		return
	}

	h.record(r.Context(), audit.Event{
		Type:        "location.deleted",
		ActorID:     user.ID,
		Resource:    "location",
		ResourceID:  locationID.String(),
		CustomerID:  &customerID,
		Description: "Location deleted",
	})

	httpx.WriteJSON(w, http.StatusOK, map[string]any{"success": true})
}

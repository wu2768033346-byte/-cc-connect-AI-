package identity

import "fmt"

// IdentityResolver validates project/session identity and manages frontend
// attachments. It uses a SessionCatalog for existence checks and an
// AttachmentRegistry for frontend tracking.
//
// IdentityResolver is process-scoped: a single instance can serve multiple
// Engine instances. ProjectKey isolation is enforced by the SessionCatalog.
type IdentityResolver struct {
	catalog  SessionCatalog
	registry *AttachmentRegistry
}

// NewIdentityResolver creates a new IdentityResolver backed by the given
// catalog. The catalog must not be nil.
func NewIdentityResolver(catalog SessionCatalog) *IdentityResolver {
	return &IdentityResolver{
		catalog:  catalog,
		registry: NewAttachmentRegistry(catalog),
	}
}

// ValidateProject checks that a ProjectKey is non-empty and exists in the catalog.
func (r *IdentityResolver) ValidateProject(project ProjectKey) error {
	if err := ValidProjectKey(project); err != nil {
		return err
	}
	if !r.catalog.ProjectExists(project) {
		return ErrProjectNotFound
	}
	return nil
}

// ResolveSession validates that a SessionIdentity exists in the catalog.
func (r *IdentityResolver) ResolveSession(identity SessionIdentity) (SessionIdentity, error) {
	if err := r.ValidateProject(identity.Project); err != nil {
		return SessionIdentity{}, err
	}
	if identity.Session == "" {
		return SessionIdentity{}, fmt.Errorf("resolve session: session ID must not be empty")
	}
	if !r.catalog.SessionExists(identity) {
		return SessionIdentity{}, ErrSessionNotFound
	}
	return identity, nil
}

// AttachFrontend registers a frontend to a session. The session must
// exist in the catalog. Returns the created Attachment on success.
func (r *IdentityResolver) AttachFrontend(identity SessionIdentity, frontend FrontendRef) (Attachment, error) {
	// Validate the session exists first
	if _, err := r.ResolveSession(identity); err != nil {
		return Attachment{}, err
	}
	return r.registry.Attach(identity, frontend)
}

// DetachFrontend removes an attachment by ID.
func (r *IdentityResolver) DetachFrontend(attachmentID AttachmentID) error {
	return r.registry.Detach(attachmentID)
}

// ListAttachments returns all attachments for a session.
func (r *IdentityResolver) ListAttachments(identity SessionIdentity) []Attachment {
	return r.registry.ListAttachments(identity)
}

// Registry returns the underlying AttachmentRegistry. For use by components
// that need direct registry access (e.g., for shutdown).
func (r *IdentityResolver) Registry() *AttachmentRegistry {
	return r.registry
}

// Close shuts down the resolver and its attachment registry. Idempotent.
func (r *IdentityResolver) Close() error {
	return r.registry.Close()
}

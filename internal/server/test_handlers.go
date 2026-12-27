package server

import "net/http"

func (s *Server) HandleFileCommentsForTest(w http.ResponseWriter, r *http.Request) {
	s.handleFileComments(w, r)
}

func (s *Server) HandlePreviewContentForTest(w http.ResponseWriter, r *http.Request) {
	newPreviewContentHandler("", s.session.Load().Origin, 0).ServeHTTP(w, r)
}

func (s *Server) ServeIndexHTMLForTest() http.HandlerFunc {
	return s.serveIndexHTML()
}

func (s *Server) SetReviewPathForTest(path string) {
	s.reviewPath = path
}

func (s *Server) HandleAttachmentsForTest(w http.ResponseWriter, r *http.Request) {
	s.handleAttachments(w, r)
}

func (s *Server) SeedPRListForTest() {
	if s.prList == nil {
		s.prList = &PRListCache{}
	}
	s.prList.SeedForTest(nil)
}

func (s *Server) SetAuthorForTest(author string) {
	s.author = author
}

func (s *Server) StoreSessionForTest(sess *Session) {
	s.session.Store(sess)
}

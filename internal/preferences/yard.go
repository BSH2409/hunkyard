package preferences

// YardRetire stops applying a rule; its evidence is kept.
func (s *Store) YardRetire(id string) error {
	_, err := s.retire(id)
	return err
}

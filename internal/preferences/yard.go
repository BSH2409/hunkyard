package preferences

func (s *Store) YardRetire(id string) error {
	_, err := s.retire(id)
	return err
}

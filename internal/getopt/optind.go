package getopt

// Rest returns the words of the command line that follow the option
// (and its argument) Next returned last, as they were given. In C that
// is what lies in memory right after optarg: the strings of argv are
// stored one after the other.
func (p *Parser) Rest() []string { return p.args[p.idx:] }
